package engine

import (
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/tetratelabs/wazero/experimental"
)

const (
	// Every PDFium instance may take freeMemory, and all that take more share sharedMemory on top.
	freeMemory   = 64 << 20
	sharedMemory = 640 << 20
	maxMemory    = freeMemory + sharedMemory
	emptyMemory  = 18 << 20
)

var memoryWait = 30 * time.Second

// memory reserves the largest size, so growing never copies, and hands everything back to the system when an instance
// ends.
type memory struct {
	mu      sync.Mutex
	changed *sync.Cond
	shared  uint64
	limit   uint64
	using   map[*linearMemory]bool
	spare   [][]byte
	last    *linearMemory
	short   func()
	waiters int
	reserve uint64
}

type refusal int32

const (
	notRefused refusal = iota
	tooMuch            // a call on a new instance wanted more than there is
	noneLeft           // others had taken too much, or earlier calls on this instance
)

type linearMemory struct {
	from    *memory
	bytes   []byte
	size    uint64
	refused refusal
	turn    uint64 // of the request it works for; the older one goes first
	fresh   bool   // nothing but the running call uses it
	paused  func(waiting bool)
	waiting bool
	stopped bool
	freed   bool
}

func newMemory(shared uint64) *memory {
	m := &memory{limit: shared, using: map[*linearMemory]bool{}, reserve: maxMemory}
	m.changed = sync.NewCond(&m.mu)
	return m
}

func (m *memory) Allocate(_, _ uint64) experimental.LinearMemory {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := &linearMemory{from: m}
	if n := len(m.spare); n > 0 {
		l.bytes, m.spare = m.spare[n-1], m.spare[:n-1]
	} else {
		bytes, err := syscall.Mmap(-1, 0, int(m.reserve), syscall.PROT_NONE,
			syscall.MAP_ANON|syscall.MAP_PRIVATE|syscall.MAP_NORESERVE)
		if err != nil {
			panic(fmt.Errorf("reserve memory for PDFium: %w", err)) // caught where the instance is started
		}
		l.bytes = bytes
	}
	m.using[l] = true
	m.last = l
	return l
}

func above(size uint64) uint64 { return max(size, freeMemory) - freeMemory }

// The memory stays where it is.
func (l *linearMemory) Reallocate(size uint64) []byte {
	m := l.from
	m.mu.Lock()
	defer m.mu.Unlock()
	if size > l.size && !l.mayGrow(size) {
		return nil
	}
	if size > l.size {
		if err := syscall.Mprotect(l.bytes[l.size:size], syscall.PROT_READ|syscall.PROT_WRITE); err != nil {
			l.refused = noneLeft
			return nil
		}
		m.shared += above(size) - above(l.size)
		l.size = size
	}
	return l.bytes[:l.size:l.size]
}

// mayGrow waits while others have what is missing, unless they wait too.
func (l *linearMemory) mayGrow(size uint64) bool {
	m := l.from
	if size > uint64(len(l.bytes)) || above(size) > m.limit {
		if l.refused = noneLeft; l.fresh {
			l.refused = tooMuch
		}
		return false
	}
	more := above(size) - above(l.size)
	if m.shared+more <= m.limit {
		return true
	}
	timeout := false
	timer := time.AfterFunc(memoryWait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		timeout = true
		m.changed.Broadcast()
	})
	defer timer.Stop()
	l.waiting = true
	m.waiters++
	if l.paused != nil {
		l.paused(true)
		defer l.paused(false)
	}
	defer func() { l.waiting = false; m.waiters-- }()
	m.changed.Broadcast()
	if m.short != nil {
		go m.short()
	}
	for m.shared+more > m.limit {
		if timeout || l.stopped || l.givesWay() {
			l.refused = noneLeft
			return false
		}
		m.changed.Wait()
	}
	return true
}

// givesWay reports whether all who took shared memory wait for more and l works for the latest request of
// them. Its request is made again on a new instance and keeps its turn, so it gets through in the end.
func (l *linearMemory) givesWay() bool {
	if above(l.size) == 0 {
		return false
	}
	for other := range l.from.using {
		if other != l && above(other.size) > 0 && (!other.waiting || other.turn > l.turn) {
			return false
		}
	}
	return true
}

func (l *linearMemory) begin(turn uint64, fresh bool, paused func(waiting bool)) {
	l.from.mu.Lock()
	defer l.from.mu.Unlock()
	l.turn, l.fresh, l.paused = turn, fresh, paused
}

// fits is how many pages like the open ones the instance can hold without taking more than its part.
func (l *linearMemory) fits(open int) int {
	l.from.mu.Lock()
	defer l.from.mu.Unlock()
	each := (l.size - min(l.size, emptyMemory)) / uint64(open)
	return int((freeMemory + l.from.limit/3 - emptyMemory) / max(each, 1))
}

// An instance that rests should rather end when it holds a large part of the shared memory for more than one page, or
// somebody waits for what it holds.
func (l *linearMemory) wasteful(pages int) bool {
	l.from.mu.Lock()
	defer l.from.mu.Unlock()
	shared := above(l.size)
	return shared > 0 && (l.from.waiters > 0 || (pages > 1 && shared > l.from.limit/3))
}

// The address range is kept for the next instance: a slice somebody still holds must not become a crash.
func (l *linearMemory) Free() {
	m := l.from
	m.mu.Lock()
	defer m.mu.Unlock()
	if l.freed {
		return
	}
	l.freed = true
	// This zeroes it too.
	if l.size == 0 || syscall.Madvise(l.bytes[:l.size], syscall.MADV_DONTNEED) == nil {
		m.spare = append(m.spare, l.bytes)
	}
	m.shared -= above(l.size)
	delete(m.using, l)
	m.changed.Broadcast()
}

// It ends the running call at its next checkpoint. The instance is of no use afterwards.
func (l *linearMemory) stop() {
	m := l.from
	m.mu.Lock()
	defer m.mu.Unlock()
	if l.freed || l.size <= stopAddress {
		return
	}
	l.stopped = true
	atomic.StoreUint32((*uint32)(unsafe.Pointer(&l.bytes[stopAddress])), 1)
	m.changed.Broadcast()
}

func (l *linearMemory) state() (size uint64, refused refusal) {
	l.from.mu.Lock()
	defer l.from.mu.Unlock()
	return l.size, l.refused
}

func (m *memory) whenShort(free func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.short = free
}

func (m *memory) newest() *linearMemory {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.last
}
