package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
)

type UnlockOptions struct {
	Copy          bool   // to a new file, instead of over the document's own
	Path          string // of the copy, "" for one next to the document
	ConfirmSigned bool
}

const maxCopies = 1000

// A password that is needed to open the document stays. replaces is the document that was closed for it. When anything
// fails, the file and the open document stay as they are.
func (st *Store) Unlock(ctx context.Context, docID string, o UnlockOptions) (unlocked *Session, replaces string, err error) {
	s, err := st.Get(docID)
	if err != nil {
		return nil, "", err
	}
	if err := s.awaitSignatures(ctx); err != nil {
		return nil, "", err
	}
	s.saving.Lock()
	defer s.saving.Unlock()
	snap := s.Snapshot()
	if err := s.canUnlock(ctx, snap, o); err != nil {
		return nil, "", err
	}
	// A file whose time alone was new has been compared now.
	snap.Identity = s.Snapshot().Identity
	data, err := s.unrestricted(ctx, snap)
	if err != nil {
		return nil, "", err
	}
	next, err := s.reopened(ctx, snap, data)
	if err != nil {
		return nil, "", err
	}
	defer func() {
		if err != nil {
			st.release(next)
		}
	}()
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}

	if err := s.canUnlock(ctx, snap, o); err != nil {
		return nil, "", err
	}
	defer s.written()
	if o.Copy {
		next.path, next.identity, err = s.writeCopy(snap.Path, o.Path, data)
	} else {
		next.path = snap.Path
		next.identity, err = s.write(snap.Path, data, snap.Path, func() error { return s.unchanged(ctx, snap) })
	}
	if err != nil {
		return nil, "", err
	}
	next.targetPath = followed(next.path)
	st.adding.Lock()
	defer st.adding.Unlock()
	// Someone may have closed the document during the write and opened its file again.
	if other := st.at(place{path: next.path, target: next.targetPath, identity: next.identity}); other != nil && other != s {
		return nil, "", errOpen
	}
	if !o.Copy {
		replaces = docID
		// The user may have closed it by now, which is as good.
		_ = st.Close(docID, true)
	}
	st.list(next)
	st.addRecent(next.path)
	st.noteFile(next)
	return next, replaces, nil
}

func (s *Session) canUnlock(ctx context.Context, snap Snapshot, o UnlockOptions) error {
	effect := EffectCopy
	if !o.Copy {
		effect = EffectFile
		if err := s.unchanged(ctx, snap); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.closed:
		return noDocument(s.ID)
	case !s.info.Restricted() && s.info.Allows(engine.MayPrint):
		return newError(CodeInvalid, "the document has no restrictions")
	case redacts(snap.State):
		return newError(CodeUnsaved, "the redacted document has to be saved first")
	case o.Path != "" && (!o.Copy || !filepath.IsAbs(o.Path)):
		return newError(CodeInvalid, "only a copy takes a path, and it must be absolute")
	}
	return s.signatureGuard(breachRewrite, effect, o.ConfirmSigned)
}

func (s *Session) unrestricted(ctx context.Context, snap Snapshot) ([]byte, error) {
	files, release, err := s.files(ctx, snap.State)
	if err != nil {
		return nil, err
	}
	defer release()
	originals, stop := s.inspectSources(ctx, files)
	defer stop()
	base := files[s.base]
	plan := engine.Assembly{Base: base, RemoveSecurity: true}
	for _, page := range snap.State.Pages {
		plan.Pages = append(plan.Pages, engine.AssemblyPage{Source: base, Index: page.Index})
	}
	var open bytes.Buffer
	if err := s.store.Engine.Assemble(ctx, plan, &open); err != nil {
		return nil, err
	}
	data, password := open.Bytes(), base.Password()
	if data, err = s.withValues(ctx, snap.State, data); err != nil {
		return nil, err
	}
	if password != "" {
		if data, err = pdfwrite.Encrypt(ctx, data, password); errors.Is(err, pdfwrite.ErrTooLarge) {
			return nil, tooLarge(err)
		} else if err != nil {
			return nil, newError(CodeUnbuilt, "put the password back: %v", err)
		}
		if err := s.needsPassword(ctx, data); err != nil {
			return nil, err
		}
	}
	result := inspect(ctx, data, password)
	info, err := s.verify(ctx, snap.State, data, password, nil)
	if err != nil {
		return nil, err
	}
	if info.Restricted() {
		return nil, newError(CodeUnbuilt, "the new file still has restrictions")
	}
	if info.Encrypted != (password != "") {
		return nil, newError(CodeUnbuilt, "the new file isn't encrypted as it should be")
	}
	if err := s.compare(ctx, snap.State, files, data, originals, result, false); err != nil {
		return nil, err
	}
	return data, s.complete(ctx, snap.State, files, originals, result)
}

// withValues adds the filled fields, which are all that can be changed in a file with restrictions.
func (s *Session) withValues(ctx context.Context, state *doc.State, data []byte) ([]byte, error) {
	if !isFilled(state) {
		return data, nil
	}
	s.mu.Lock()
	info := s.info
	s.mu.Unlock()
	info.Encrypted = false
	changes, _, err := s.changes(ctx, state, info)
	if err != nil {
		return nil, err
	}
	data, _, err = pdfwrite.Append(ctx, io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), "", changes)
	switch {
	case errors.Is(err, pdfwrite.ErrDraw):
		return nil, DrawError(err)
	case errors.Is(err, pdfwrite.ErrTooLarge):
		return nil, tooLarge(err)
	case err != nil:
		return nil, newError(CodeUnbuilt, "add the values of the form: %v", err)
	}
	return data, nil
}

func (s *Session) needsPassword(ctx context.Context, data []byte) error {
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), "")
	if err != nil {
		return err
	}
	defer s.store.Engine.Forget(file)
	if _, _, err := s.store.describe(ctx, file); engine.CodeOf(err) != engine.CodePassword {
		return newError(CodeUnbuilt, "the new file opens without its password: %v", err)
	}
	return nil
}

// reopened is the new file as a document at the place where the old one was, not listed yet.
func (s *Session) reopened(ctx context.Context, snap Snapshot, data []byte) (*Session, error) {
	password := s.Source(s.base).Password()
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), password)
	if err != nil {
		return nil, err
	}
	next, err := s.store.newSession(ctx, file)
	if err != nil {
		return nil, err
	}
	next.password, next.mode, next.position = password, Edit, s.position
	if s.store.Desktop != nil {
		if at, ok := s.store.Desktop.Position(snap.Path); ok {
			next.position = &at
		}
	}
	return next, nil
}

func (s *Session) writeCopy(original, path string, data []byte) (written, identity string, err error) {
	created := path == ""
	if created {
		if path, err = createCopy(original); err != nil {
			return "", "", diskError(err)
		}
	}
	path = filepath.Clean(path)
	if s.store.At(path) != nil {
		err = errOpen
	} else {
		err = s.reserve(path)
	}
	if err == nil {
		identity, err = s.write(path, data, original, always)
	}
	if err != nil && created {
		_ = os.Remove(path) // an empty file is all it can leave
	}
	return path, identity, err
}

// The empty file takes the free name, so no other program can.
func createCopy(original string) (string, error) {
	mode := modeOf(original)
	name := filepath.Base(original)
	extension := filepath.Ext(name)
	if !strings.EqualFold(extension, ".pdf") {
		extension = ""
	}
	name = strings.TrimSuffix(name, extension)
	for number := 1; number <= maxCopies; number++ {
		label := "copy"
		if number > 1 {
			label = fmt.Sprintf("copy %d", number)
		}
		path := filepath.Join(filepath.Dir(original), fmt.Sprintf("%s (%s)%s", name, label, extension))
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := closeFile(file); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	return "", fmt.Errorf("no free name for a copy of %s", original)
}
