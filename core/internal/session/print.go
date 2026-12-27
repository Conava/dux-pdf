package session

import (
	"bytes"
	"context"
	"slices"

	"github.com/Conava/dux-pdf/core/internal/desktop"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
)

const CodeBusy = "BUSY"

// Print shows the desktop's print dialog and prints the document as it is when the dialog is closed, unsaved changes
// included. The document itself doesn't change. page is the id of the page that is looked at. preparing is called
// once the dialog is closed and the file for the printer is made. Closing the document closes the dialog.
func (s *Session) Print(ctx context.Context, title, page string, preparing func()) error {
	s.mu.Lock()
	closed, allowed := s.closed, s.info.Allows(engine.MayPrint)
	busy := s.printing
	if !closed && allowed && !busy {
		s.printing = true
	}
	s.mu.Unlock()
	switch {
	case closed:
		return noDocument(s.ID)
	case !allowed:
		return newError(CodeNotAllowed, "the document doesn't allow printing")
	case busy:
		return newError(CodeBusy, "the document is being printed already")
	}
	defer func() {
		s.mu.Lock()
		s.printing = false
		s.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()

	return s.store.Desktop.Print(ctx, title, func() (desktop.Printable, error) {
		preparing()
		state := s.Snapshot().State
		current := slices.IndexFunc(state.Pages, func(p *doc.Page) bool { return p.ID == page })
		return desktop.Printable{
			Current: max(current, 0),
			Pages:   len(state.Pages),
			Make: func(ctx context.Context, choice desktop.PrintChoice) ([]byte, error) {
				return s.printed(ctx, state, engine.Sheet(choice))
			},
		}, nil
	})
}

// printed is the file that saving a copy would write, made into what a printer gets. None of it goes to disk.
func (s *Session) printed(ctx context.Context, state *doc.State, sheet engine.Sheet) ([]byte, error) {
	// The opened file must not be written while it is read.
	s.saving.Lock()
	defer s.saving.Unlock()
	base := s.Source(s.base)
	if base == nil {
		return nil, noDocument(s.ID)
	}
	// A copy without the signature is nothing to ask about: it only goes to the printer.
	data, _, err := s.build(ctx, state, EffectCopy, true)
	if err != nil {
		return nil, err
	}
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), base.Password())
	if err != nil {
		return nil, err
	}
	defer s.store.Engine.Forget(file)
	var out bytes.Buffer
	if err := s.store.Engine.Print(ctx, file, sheet, &out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
