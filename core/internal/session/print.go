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

// effectPaper is for the file made for the printer, which is never saved.
const effectPaper Effect = "paper"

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
		state, err := s.printable(ctx)
		if err != nil {
			return desktop.Printable{}, err
		}
		current := slices.IndexFunc(state.Pages, func(p *doc.Page) bool { return p.ID == page })
		return desktop.Printable{
			Current: max(current, 0),
			Pages:   len(state.Pages),
			Make: func(ctx context.Context, choice desktop.PrintChoice) ([]byte, error) {
				return s.printed(ctx, state, engine.Sheet{
					Pages: choice.Pages, Scale: choice.Scale, PerSheet: choice.PerSheet, Layout: choice.Layout, Paper: choice.Paper,
				})
			},
		}, nil
	})
}

// printable is the document once its forms are read, so that values the file has no look for are drawn.
func (s *Session) printable(ctx context.Context) (*doc.State, error) {
	for _, id := range s.sourceIDs() {
		s.mu.Lock()
		src := s.sources[id]
		s.mu.Unlock()
		if src == nil {
			continue
		}
		select {
		case <-s.formReading(id, src).told:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.Snapshot().State, nil
}

// replies lists, by page, the annotations of file that answer another one. The window doesn't draw them.
func (s *Session) replies(ctx context.Context, file *engine.Source, pages []int) (map[int][]int, error) {
	found := map[int][]int{}
	err := s.store.Engine.With(ctx, file, engine.Background, func(d engine.Doc) error {
		for _, index := range pages {
			if _, done := found[index]; done || index < 0 {
				continue
			}
			raw, err := d.Annots(index)
			if err != nil {
				return err
			}
			found[index] = new(doc.Page).Replies(fileAnnots(raw, 0))
		}
		return nil
	})
	return found, err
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
	data, _, err := s.build(ctx, state, effectPaper, true, nil)
	if err != nil {
		return nil, err
	}
	file, err := engine.NewSource(bytes.NewReader(data), int64(len(data)), base.Password())
	if err != nil {
		return nil, err
	}
	defer s.store.Engine.Forget(file)
	if sheet.Omit, err = s.replies(ctx, file, sheet.Pages); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := s.store.Engine.Print(ctx, file, sheet, &out); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
