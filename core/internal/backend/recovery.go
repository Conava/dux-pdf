package backend

import (
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/duxlabs-dev/dux-go/paths"

	"github.com/Conava/dux-pdf/core/internal/appname"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/recovery"
	"github.com/Conava/dux-pdf/core/internal/session"
)

const (
	maxLeftBehind    = 50
	recoveryLimit    = 2 * time.Minute
	recoveryPatience = 5 * time.Second // for what still runs when the app ends
)

// SettleTime is how long a recovered document has to be open before it counts as harmless. Tests change it.
var SettleTime = 10 * time.Second

// recoveryModule brings documents back that a crash left behind.
type recoveryModule struct {
	bus   *ipc.EventBus
	store *session.Store
	dir   *recovery.Dir
	told  sync.Once
	ended context.Context
	end   context.CancelFunc
	// blamed says that the interface ended by itself, which counts as a crash. It is set before Close.
	blamed bool

	claiming sync.Mutex
	// opening holds a value while a document is brought back. lastOpened belongs to whoever put it there.
	opening    chan struct{}
	lastOpened time.Time

	mu   sync.Mutex
	left []*leftBehind
}

type leftBehind struct {
	folder *recovery.Folder
	given  context.Context // ends when the user gives the changes up
	give   context.CancelFunc

	busy      sync.Mutex // held while the folder is used
	passwords []string   // of its files, as far as the user has given them

	// Guarded by the module's mu.
	docID     string // once it is open
	draftLost bool
	gone      bool // the folder isn't ours any more
}

func newRecoveryModule(bus *ipc.EventBus) *recoveryModule {
	m := &recoveryModule{
		bus: bus, dir: recovery.Open(filepath.Join(paths.XDGStateHome(), appname.Name, "recovery")),
		opening: make(chan struct{}, 1),
	}
	m.ended, m.end = context.WithCancel(context.Background())
	return m
}

func (m *recoveryModule) Routes(mux *ipc.Mux) {
	mux.Handle("recovery.list", m.list)
	mux.Handle("recovery.open", m.open)
	mux.Handle("recovery.discard", m.discard)
	mux.Handle("doc.draft", withSession(m.store, draft))
}

// Close leaves what still waits for the next start.
func (m *recoveryModule) Close() {
	m.end()
	released := make(chan struct{})
	go func() {
		defer close(released)
		m.claiming.Lock()
		defer m.claiming.Unlock()
		for _, l := range m.waiting() {
			l.busy.Lock()
			if m.take(l) {
				l.folder.Release()
			}
			l.busy.Unlock()
		}
		if !m.blamed {
			m.settle()
		}
	}()
	select {
	case <-released:
	case <-time.After(recoveryPatience):
		log.Warnf("a document is still being brought back")
	}
}

// settle is for a plain end: no document that is open was the cause of a crash.
func (m *recoveryModule) settle() {
	m.mu.Lock()
	open := slices.DeleteFunc(slices.Clone(m.left), func(l *leftBehind) bool { return l.docID == "" })
	m.mu.Unlock()
	for _, l := range open {
		l.settle()
	}
}

func (l *leftBehind) settle() {
	if err := l.folder.Settle(); err != nil {
		log.Warnf("the count of recoveries can't be deleted: %v", err)
	}
}

// unkept is called for each document whose changes can't be kept. One message is enough for the window.
func (m *recoveryModule) unkept(err error) {
	log.Warnf("changes can't be kept for recovery: %v", err)
	m.told.Do(func() { m.bus.Publish("recovery", map[string]any{"code": unkeptCode(err)}) })
}

func unkeptCode(err error) string {
	switch {
	case errors.Is(err, recovery.ErrTooLarge), errors.Is(err, syscall.EFBIG):
		return "TOOLARGE"
	case isFull(err):
		return "NOSPACE"
	}
	return errorCode(err)
}

func isFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT)
}

func (m *recoveryModule) waiting() []*leftBehind {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(m.left), func(l *leftBehind) bool {
		return l.gone || l.docID != "" || l.given.Err() != nil
	})
}

// take says whether the caller may do away with the folder. It holds busy.
func (m *recoveryModule) take(l *leftBehind) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if l.gone || l.docID != "" {
		return false
	}
	l.gone, l.passwords = true, nil
	return true
}

func (m *recoveryModule) list(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	documents := []map[string]any{}
	for _, l := range m.claim() {
		title := ""
		if l.folder.Path != "" {
			title = filepath.Base(l.folder.Path)
		}
		documents = append(documents, map[string]any{
			"id": l.folder.ID, "path": pathname.Text(l.folder.Path), "title": title, "locked": l.folder.Locked,
		})
	}
	respond(w, req, map[string]any{"documents": documents})
}

func (m *recoveryModule) claim() []*leftBehind {
	m.claiming.Lock()
	defer m.claiming.Unlock()
	known := m.waiting()
	if m.ended.Err() != nil {
		return nil
	}
	for _, folder := range m.dir.Claim(maxLeftBehind - len(known)) {
		l := &leftBehind{folder: folder}
		l.given, l.give = context.WithCancel(context.Background())
		known = append(known, l)
		m.mu.Lock()
		m.left = append(m.left, l)
		m.mu.Unlock()
	}
	return known
}

func (m *recoveryModule) find(p map[string]any) (*leftBehind, error) {
	id := params.StringOpt(p, "id", "")
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.left {
		if l.folder.ID == id {
			return l, nil
		}
	}
	return nil, errNothingLeft
}

var (
	errNothingLeft = codedError{"NODOC", "no such document to bring back"}
	errImpossible  = codedError{"RECOVERY", "the changes can't be brought back"}
)

func (m *recoveryModule) open(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	l, err := m.find(req.Params)
	if err != nil {
		answer(w, req, nil, err)
		return
	}
	fields, err := m.bringBack(ctx, l, params.StringOpt(req.Params, "password", ""))
	var locked *lockedError
	if errors.As(err, &locked) {
		// The name isn't logged, since it may be a secret of a protected document.
		log.Infof("%s: %v", req.Method, err)
		if req.ID != 0 {
			w.Respond(req.ID, map[string]any{
				"ok": false, "code": locked.Code(), "message": err.Error(), "name": locked.Name, "wrong": locked.wrong,
			})
		}
		return
	}
	answerDocument(m.store, w, req, fields, err)
}

type lockedError struct {
	*session.LockedError
	wrong bool
}

// One document at a time, so that after a crash only one can be the cause.
func (m *recoveryModule) bringBack(ctx context.Context, l *leftBehind, password string) (map[string]any, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer context.AfterFunc(m.ended, stop)()
	defer context.AfterFunc(l.given, stop)()

	select {
	case m.opening <- struct{}{}:
		defer func() { <-m.opening }()
	case <-ctx.Done():
		return nil, l.stopped(ctx)
	}
	l.busy.Lock()
	defer l.busy.Unlock()
	m.mu.Lock()
	gone, docID, draftLost := l.gone, l.docID, l.draftLost
	m.mu.Unlock()
	switch {
	case gone, l.given.Err() != nil:
		return nil, errNothingLeft
	case docID != "":
		// The answer to an earlier call may have been lost with its connection.
		s, err := m.store.Get(docID)
		if err != nil {
			return nil, errNothingLeft
		}
		return recovered(s, true, draftLost), nil
	}
	if l.folder.Tries > 0 {
		select {
		case <-time.After(time.Until(m.lastOpened.Add(SettleTime))):
		case <-ctx.Done():
			return nil, l.stopped(ctx)
		}
	}
	last := l.folder.Tries+1 >= recovery.MaxTries
	counted := true
	switch err := l.folder.Try(); {
	case errors.Is(err, recovery.ErrTries):
		return nil, m.setAside(l, err)
	case isFull(err):
		// The changes are of more use now than the count. They can be saved on another disk.
		log.Warnf("recovering without counting it: %v", err)
		counted = false
	case err != nil:
		return nil, err
	}

	s, draftLost, err := m.attempt(ctx, l, password, last)
	switch {
	case err == nil:
		m.opened(l, s, draftLost)
		if l.given.Err() != nil {
			return nil, errNothingLeft // recovery.discard closes it
		}
		return recovered(s, false, draftLost), nil
	case errors.Is(err, recovery.ErrDamaged), errors.Is(err, recovery.ErrFormat):
		return nil, m.setAside(l, err)
	}
	var locked *session.LockedError
	switch {
	case errors.As(err, &locked):
		// One that had opened something before isn't the one that is asked for.
		wrong := password != "" && (slices.Contains(l.passwords, password) || !slices.Contains(locked.Opened, password))
		l.passwords = locked.Opened
		err = &lockedError{locked, wrong}
	case ctx.Err() != nil:
		err = l.stopped(ctx)
	default:
		return nil, err
	}
	if counted {
		if err := l.folder.Untry(); err != nil {
			log.Warnf("the count of recoveries can't be written: %v", err)
		}
	}
	return nil, err
}

func recovered(s *session.Session, existing, draftLost bool) map[string]any {
	fields := s.Document()
	fields["existing"], fields["draftLost"] = existing, draftLost
	return fields
}

func (l *leftBehind) stopped(ctx context.Context) error {
	if l.given.Err() != nil {
		return errNothingLeft
	}
	return ctx.Err()
}

func (m *recoveryModule) attempt(ctx context.Context, l *leftBehind, password string, last bool) (*session.Session, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, recoveryLimit)
	defer cancel()
	passwords := slices.Clone(l.passwords)
	if password != "" && !slices.Contains(passwords, password) {
		passwords = append(passwords, password)
	}
	// What wasn't finished is the likeliest reason for the crash.
	return m.store.Recover(ctx, l.folder, passwords, !last)
}

func (m *recoveryModule) opened(l *leftBehind, s *session.Session, draftLost bool) {
	m.lastOpened, l.passwords = time.Now(), nil
	m.mu.Lock()
	l.docID, l.draftLost = s.ID, draftLost
	m.mu.Unlock()
	time.AfterFunc(SettleTime, func() {
		if m.ended.Err() == nil {
			l.settle()
		}
	})
}

// The caller holds busy.
func (m *recoveryModule) setAside(l *leftBehind, cause error) error {
	log.Warnf("changes can't be brought back and are set aside: %v", cause)
	if m.take(l) {
		if err := l.folder.Fail(failCode(cause)); err != nil {
			log.Warnf("set changes aside: %v", err)
		}
	}
	return errImpossible
}

func failCode(cause error) string {
	switch {
	case errors.Is(cause, recovery.ErrTries):
		return "TRIES"
	case errors.Is(cause, recovery.ErrFormat):
		return "FORMAT"
	}
	return "DAMAGED"
}

func (m *recoveryModule) discard(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	l, err := m.find(req.Params)
	if err == nil {
		err = m.giveUp(l)
	}
	answer(w, req, nil, err)
}

func (m *recoveryModule) giveUp(l *leftBehind) error {
	l.give()
	l.busy.Lock()
	defer l.busy.Unlock()
	if m.take(l) {
		return l.folder.Remove()
	}
	m.mu.Lock()
	docID := l.docID
	m.mu.Unlock()
	if docID == "" {
		return nil
	}
	if err := m.store.Close(docID, true); err != nil && errorCode(err) != session.CodeNoDocument {
		return err
	}
	return nil
}

func draft(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	base, err := params.Int(p, "baseRev")
	if err != nil {
		return nil, codedError{"INVALID", err.Error()}
	}
	list, ok := p["ops"].([]any)
	if !ok && p["ops"] != nil {
		return nil, codedError{"INVALID", "doc.draft needs a list of operations"}
	}
	ops := make([]jsontext.Value, len(list))
	for i, op := range list {
		if ops[i], err = json.Marshal(op); err != nil {
			return nil, codedError{"INVALID", err.Error()}
		}
	}
	return nil, s.Draft(base, ops)
}
