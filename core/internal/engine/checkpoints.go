package engine

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
)

// Go can't stop a goroutine inside compiled WebAssembly. A garbage collection has to, so one long call into PDFium
// would freeze the whole app. addCheckpoints therefore rewrites the module: every loop that could run for long counts
// down, and at zero it calls into Go, where the goroutine can be stopped. wazero can do that by itself
// (WithCloseOnContextDone), but then drawing a page takes about three times as long.
//
// When the word of memory at stopAddress, below PDFium's data, is not zero, the next checkpoint ends the call with a
// trap.
const (
	stopAddress     = 1020
	checkpointEvery = 1000
	// It does nothing but return a number while no time function is set.
	checkpointImport = "FSDK_SetTimeFunction_CB"
)

const (
	sectionType     = 1
	sectionImport   = 2
	sectionFunction = 3
	sectionGlobal   = 6
	sectionCode     = 10
	sectionData     = 11
)

type section struct {
	id   byte
	body []byte
}

var errModule = errors.New("unexpected WebAssembly")

func addCheckpoints(module []byte) (changed []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			changed, err = nil, fmt.Errorf("%w: %v", errModule, r)
		}
	}()
	sections := splitSections(module)
	body := func(id byte) *[]byte {
		for i := range sections {
			if sections[i].id == id {
				return &sections[i].body
			}
		}
		panic(fmt.Sprintf("no section %d", id))
	}
	imported, visit := importedFunctions(*body(sectionImport))
	first := firstData(*body(sectionData))
	if first < stopAddress+4 {
		return nil, fmt.Errorf("%w: data at %d", errModule, first)
	}

	types := wasmReader{data: *body(sectionType)}
	noArguments := types.number()
	*body(sectionType) = append(appendNumber(nil, noArguments+1), append(types.rest(), 0x60, 0, 0)...)

	functions := wasmReader{data: *body(sectionFunction)}
	count := functions.number()
	*body(sectionFunction) = append(appendNumber(nil, count+1), appendNumber(functions.rest(), noArguments)...)

	globals := wasmReader{data: *body(sectionGlobal)}
	counter := globals.number()
	if stack := globals.stackStart(); counter != 1 || stack < first {
		return nil, fmt.Errorf("%w: %d variables, stack from %d down, data from %d", errModule, counter, stack, first)
	}
	*body(sectionGlobal) = append(appendNumber(nil, counter+1),
		append(globals.data[1:], 0x7f, 1, opConst, 1, opEnd)...) // a variable that starts at 1

	code := wasmReader{data: *body(sectionCode)}
	if code.number() != count {
		panic("functions without code")
	}
	defined := make([]function, count)
	for i := range defined {
		defined[i] = readFunction(code.take(int(code.number())))
	}
	markShort(defined, imported)
	out := appendNumber(make([]byte, 0, len(code.data)*21/20), count+1)
	check := checkpointCall(imported+count, counter)
	for i := range defined {
		out = appendSized(out, defined[i].with(check, defined, imported))
	}
	*body(sectionCode) = appendSized(out, checkpointBody(visit, counter))

	changed = slices.Clone(module[:8])
	for _, s := range sections {
		changed = appendSized(append(changed, s.id), s.body)
	}
	return changed, nil
}

const (
	opUnreachable = 0x00
	opLoop        = 0x03
	opIf          = 0x04
	opEnd         = 0x0b
	opCall        = 0x10
	opDrop        = 0x1a
	opGetGlobal   = 0x23
	opSetGlobal   = 0x24
	opLoad        = 0x28
	opConst       = 0x41
	opIsZero      = 0x45
	opAdd         = 0x6a
	opAnd         = 0x71
	opShiftSigned = 0x75
	opShift       = 0x76
	noResult      = 0x40
)

func checkpointCall(function, counter uint32) []byte {
	code := appendNumber([]byte{opGetGlobal}, counter)
	code = append(code, opConst, 0x7f, opAdd, opSetGlobal) // minus 1
	code = appendNumber(code, counter)
	code = appendNumber(append(code, opGetGlobal), counter)
	code = append(code, opIsZero, opIf, noResult)
	code = appendNumber(append(code, opCall), function)
	return append(code, opEnd)
}

func checkpointBody(visit, counter uint32) []byte {
	code := appendSigned([]byte{0, opConst}, checkpointEvery)
	code = appendNumber(append(code, opSetGlobal), counter)
	code = appendNumber(append(code, opCall), visit)
	code = append(code, opDrop, opConst, 0, opLoad, 2)
	code = appendNumber(code, stopAddress)
	return append(code, opIf, noResult, opUnreachable, opEnd, opEnd)
}

type function struct {
	code  []byte
	loops []loop
	calls []uint32
	short bool // it has no loop and calls only short ones
	open  bool // it calls through a table
	bits  bool // it takes bits out of bytes
}

type loop struct {
	at    int
	calls []uint32
	busy  bool // there is a loop or a call through a table in it
	slow  bool // it takes bits out of bytes, or reads digits
}

// bitAccess notices the two halves of how compiled code finds a bit: dividing its number by 8 for the byte,
// and the remainder for the place in it.
type bitAccess struct {
	at         int  // the instruction after the last constant
	constant   byte // that constant, when it is a small one
	byte, rest bool
}

func (b *bitAccess) see(code []byte, at int) bool {
	op := code[at]
	if at == b.at {
		b.byte = b.byte || b.constant == 3 && (op == opShift || op == opShiftSigned)
		b.rest = b.rest || b.constant == 7 && op == opAnd
	}
	if op == opConst {
		b.at, b.constant = at+2, code[at+1]
	}
	return b.byte && b.rest
}

func readFunction(code []byte) function {
	f := function{code: code}
	r := wasmReader{data: code}
	for range r.number() {
		r.number()
		r.at++
	}
	var bits bitAccess // since the last loop began or the function did
	var open []int     // the place in loops of each open block, -1 for one that is none
	inLoops := func(do func(*loop)) {
		for _, i := range open {
			if i >= 0 {
				do(&f.loops[i])
			}
		}
	}
	for r.at < len(code) {
		op := code[r.at]
		if bits.see(code, r.at) {
			f.bits = true
			inLoops(func(l *loop) { l.slow = true })
		}
		// Data in hexadecimal digits ends with this character. A small file can unfold into hundreds of megabytes of it.
		if op == opConst && code[r.at+1] == '>' {
			inLoops(func(l *loop) { l.slow = true })
		}
		opens, closes, calls := r.instruction()
		switch {
		case calls == anyFunction:
			f.open = true
			inLoops(func(l *loop) { l.busy = true })
		case calls != noFunction:
			f.calls = append(f.calls, uint32(calls))
			inLoops(func(l *loop) { l.calls = append(l.calls, uint32(calls)) })
		case opens && op == opLoop:
			inLoops(func(l *loop) { l.busy = true })
			bits = bitAccess{}
			open = append(open, len(f.loops))
			f.loops = append(f.loops, loop{at: r.at})
		case opens:
			open = append(open, -1)
		case closes && len(open) > 0:
			open = open[:len(open)-1]
		case closes && r.at == len(code):
			return f
		case closes:
			panic("code after the end of a function")
		}
	}
	panic("a block without an end")
}

// markShort starts from functions that call nothing, so recursive ones are never short.
func markShort(defined []function, imported uint32) {
	for changed := true; changed; {
		changed = false
		for i := range defined {
			f := &defined[i]
			if !f.short && !f.open && len(f.loops) == 0 && allShort(f.calls, defined, imported) {
				f.short, changed = true, true
			}
		}
	}
}

func allShort(calls []uint32, defined []function, imported uint32) bool {
	return !slices.ContainsFunc(calls, func(i uint32) bool { return i < imported || !defined[i-imported].short })
}

func takesBits(calls []uint32, defined []function, imported uint32) bool {
	return slices.ContainsFunc(calls, func(i uint32) bool { return defined[i-imported].bits })
}

// with leaves out loops that call only short functions: they are the innermost ones, where a checkpoint would cost
// most, and they pass over a piece of memory once. Going through it bit by bit or digit by digit takes several seconds,
// though, so loops that do get one too.
func (f *function) with(check []byte, defined []function, imported uint32) []byte {
	out := make([]byte, 0, len(f.code)+len(f.loops)*len(check))
	from := 0
	for _, l := range f.loops {
		if l.busy || l.slow || !allShort(l.calls, defined, imported) || takesBits(l.calls, defined, imported) {
			out = append(append(out, f.code[from:l.at]...), check...)
			from = l.at
		}
	}
	return append(out, f.code[from:]...)
}

type wasmReader struct {
	data []byte
	at   int
}

func (r *wasmReader) number() uint32 {
	n, size := binary.Uvarint(r.data[r.at:])
	if size <= 0 || n > 1<<32-1 {
		panic("bad number")
	}
	r.at += size
	return uint32(n)
}

func (r *wasmReader) skipNumber() {
	for r.data[r.at] >= 0x80 {
		r.at++
	}
	r.at++
}

func (r *wasmReader) take(n int) []byte {
	part := r.data[r.at : r.at+n]
	r.at += n
	return part
}

// The module's only variable is the top of the stack.
func (r *wasmReader) stackStart() uint32 {
	if head := r.take(3); head[0] != 0x7f || head[1] != 1 || head[2] != opConst {
		panic("the first variable is not the stack's")
	}
	start := r.number()
	if r.take(1)[0] != opEnd {
		panic("the stack starts at a computed address")
	}
	return start
}

func (r *wasmReader) rest() []byte { return slices.Clip(r.data[r.at:]) }

func (r *wasmReader) name() string { return string(r.take(int(r.number()))) }

const (
	noFunction  = -1
	anyFunction = -2 // called through a table
)

func (r *wasmReader) instruction() (opens, closes bool, calls int64) {
	op := r.data[r.at]
	r.at++
	switch {
	case op >= 0x02 && op <= 0x04, op == 0x06: // block, loop, if, try
		r.skipNumber()
		return true, false, noFunction
	case op == 0x1f: // try_table
		r.skipNumber()
		for range r.number() {
			kind := r.data[r.at]
			r.at++
			if kind < 2 {
				r.skipNumber()
			}
			r.skipNumber()
		}
		return true, false, noFunction
	case op == opEnd:
		return false, true, noFunction
	case op == 0x18: // delegate
		r.skipNumber()
		return false, true, noFunction
	case op == opCall, op == 0x12: // call, return_call
		return false, false, int64(r.number())
	case op == 0x11, op == 0x13: // the same through a table
		r.skipNumber()
		r.skipNumber()
		return false, false, anyFunction
	case op == 0x0e: // br_table
		for range r.number() + 1 {
			r.skipNumber()
		}
	case op == 0x07, op == 0x08, op == 0x09, op == 0x0c, op == 0x0d, op >= 0x20 && op <= 0x26,
		op == 0x3f, op == 0x40, op == 0x41, op == 0x42, op == 0xd0, op == 0xd2:
		r.skipNumber()
	case op >= 0x28 && op <= 0x3e: // load and store
		r.skipNumber()
		r.skipNumber()
	case op == 0x43:
		r.at += 4
	case op == 0x44:
		r.at += 8
	case op == 0x1c: // select with types
		r.at += int(r.number())
	case op == 0xfc:
		switch kind := r.number(); {
		case kind <= 7:
		case kind == 9, kind == 11, kind == 13, kind >= 15 && kind <= 17:
			r.skipNumber()
		case kind == 8, kind == 10, kind == 12, kind == 14:
			r.skipNumber()
			r.skipNumber()
		default:
			panic(fmt.Sprintf("instruction fc %d", kind))
		}
	case op == 0xfd: // vectors
		switch kind := r.number(); {
		case kind <= 11, kind == 92, kind == 93:
			r.skipNumber()
			r.skipNumber()
		case kind == 12, kind == 13:
			r.at += 16
		case kind >= 21 && kind <= 34:
			r.at++
		case kind >= 84 && kind <= 91:
			r.skipNumber()
			r.skipNumber()
			r.at++
		case kind > 275:
			panic(fmt.Sprintf("instruction fd %d", kind))
		}
	case op <= 0x01, op == 0x05, op == 0x0a, op == 0x0f, op == 0x19, op == opDrop, op == 0x1b,
		op >= 0x45 && op <= 0xc4, op == 0xd1:
	default:
		panic(fmt.Sprintf("instruction %x", op))
	}
	return false, false, noFunction
}

func splitSections(module []byte) (sections []section) {
	if len(module) < 8 || string(module[:4]) != "\x00asm" {
		panic("no module")
	}
	r := wasmReader{data: module, at: 8}
	for r.at < len(module) {
		id := r.take(1)[0]
		sections = append(sections, section{id, slices.Clip(r.take(int(r.number())))})
	}
	return sections
}

// visit is the one that checkpoints call.
func importedFunctions(body []byte) (count, visit uint32) {
	r := wasmReader{data: body}
	found := false
	limits := func() {
		flags := r.number()
		r.skipNumber()
		if flags&1 != 0 {
			r.skipNumber()
		}
	}
	for range r.number() {
		r.name()
		name := r.name()
		switch kind := r.take(1)[0]; kind {
		case 0:
			r.number()
			if name == checkpointImport {
				visit, found = count, true
			}
			count++
		case 1:
			r.at++
			limits()
		case 2:
			limits()
		case 3:
			panic("an imported variable")
		case 4:
			r.at++
			r.number()
		}
	}
	if !found {
		panic(checkpointImport + " is missing")
	}
	return count, visit
}

func firstData(body []byte) uint32 {
	r := wasmReader{data: body}
	lowest := uint32(1<<32 - 1)
	for range r.number() {
		switch r.number() {
		case 0:
			if r.take(1)[0] != opConst {
				panic("data at a computed address")
			}
			lowest = min(lowest, r.number())
			r.at++
		case 1:
		default:
			panic("data in another memory")
		}
		r.take(int(r.number()))
	}
	return lowest
}

func appendNumber(out []byte, n uint32) []byte { return binary.AppendUvarint(out, uint64(n)) }

func appendSigned(out []byte, n int32) []byte {
	for {
		low := byte(n & 0x7f)
		n >>= 7
		if (n == 0 && low&0x40 == 0) || (n == -1 && low&0x40 != 0) {
			return append(out, low)
		}
		out = append(out, low|0x80)
	}
}

func appendSized(out, body []byte) []byte {
	return append(appendNumber(out, uint32(len(body))), body...)
}
