package backend

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/duxlabs-dev/dux-go/ipc"
	"github.com/duxlabs-dev/dux-go/ipc/params"

	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/session"
	"github.com/Conava/dux-pdf/core/internal/text"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

type editModule struct {
	store *session.Store
	text  *text.Service
}

func (m *editModule) Routes(mux *ipc.Mux) {
	mux.Handle("doc.edit", withSession(m.store, m.edit))
	mux.Handle("text.markup", withSession(m.store, m.markup))
	mux.Handle("doc.undo", withSession(m.store, m.undo))
	mux.Handle("doc.redo", withSession(m.store, m.redo))
	mux.Handle("source.inspect", m.inspect)
	mux.Handle("textbox.layout", m.layout)
}

func mutation(p map[string]any) (session.Mutation, error) {
	base, err := params.Int(p, "baseRev")
	if err != nil {
		return session.Mutation{}, codedError{"INVALID", err.Error()}
	}
	return session.Mutation{BaseRev: base, ConfirmSigned: params.BoolOpt(p, "confirmSigned", false)}, nil
}

func changed(result session.Result, err error) (map[string]any, error) {
	if result.Created == nil {
		result.Created = []string{}
	}
	return map[string]any{"rev": result.Rev, "created": result.Created}, err
}

func (m *editModule) edit(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	change, err := mutation(p)
	if err != nil {
		return nil, err
	}
	change.Only = params.StringOpt(p, "only", "")
	op, err := json.Marshal(p["op"])
	if err != nil {
		return nil, codedError{"INVALID", err.Error()}
	}
	result, err := s.Edit(ctx, change, op)
	fields, err := changed(result, err)
	fields["removed"] = result.Removed
	return fields, err
}

func (m *editModule) markup(ctx context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	change, err := mutation(p)
	if err != nil {
		return nil, err
	}
	var selection struct {
		From, To text.Point
		Unit     text.Unit
		Kind     doc.Kind
		Color    string
	}
	raw, err := json.Marshal(p)
	if err == nil {
		err = json.Unmarshal(raw, &selection)
	}
	if err != nil {
		return nil, codedError{"INVALID", err.Error()}
	}
	return changed(s.Markup(ctx, change, selection.Kind, selection.Color, func() ([]doc.PageAnnot, error) {
		pages, err := m.text.Quads(ctx, s.ID, selection.From, selection.To, selection.Unit)
		annots := make([]doc.PageAnnot, len(pages))
		for i, page := range pages {
			annots[i] = doc.PageAnnot{Page: page.Page, Annot: doc.Annot{Quads: page.Quads}}
		}
		return annots, err
	}))
}

func (m *editModule) undo(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	return step(p, s.Undo)
}

func (m *editModule) redo(_ context.Context, s *session.Session, p map[string]any) (map[string]any, error) {
	return step(p, s.Redo)
}

func step(p map[string]any, do func(baseRev int) (session.Result, error)) (map[string]any, error) {
	change, err := mutation(p)
	if err != nil {
		return nil, err
	}
	result, err := do(change.BaseRev)
	return map[string]any{"rev": result.Rev}, err
}

func (m *editModule) inspect(ctx context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	path, err := params.StringNonEmpty(req.Params, "path")
	if err != nil {
		answer(w, req, nil, codedError{"INVALID", err.Error()})
		return
	}
	found, err := m.store.Inspect(ctx, path, params.StringOpt(req.Params, "password", ""))
	answer(w, req, map[string]any{
		"kind": found.Kind, "pages": found.Pages, "restricted": found.Restricted, "protected": found.Protected,
	}, err)
}

func (m *editModule) layout(_ context.Context, w *ipc.ConnWriter, req ipc.Request, _ *ipc.Subscriber) {
	fields, err := layoutTextBox(req.Params)
	answer(w, req, fields, err)
}

const maxTextBoxSide = 14400

func layoutTextBox(p map[string]any) (map[string]any, error) {
	written, size, width := params.StringOpt(p, "text", ""), params.FloatOpt(p, "fontSize", 0), params.FloatOpt(p, "width", 0)
	if !(size > 0 && size <= maxTextBoxSide && width > 0 && width <= maxTextBoxSide) {
		return nil, codedError{"INVALID", "textbox.layout needs a fontSize and a width"}
	}
	laidOut, missing, err := layoutWithout(doc.CleanText(written), size, width)
	if err != nil {
		return nil, session.DrawError(err)
	}
	fields := map[string]any{
		"seq": p["seq"], "height": laidOut.Height, "family": laidOut.Family, "families": laidOut.Families,
	}
	if missing != "" {
		fields["missing"] = missing
	}
	return fields, nil
}

// The editor keeps its size while the text has a character that no font has.
func layoutWithout(written string, size, width float64) (r typeset.Result, missing string, err error) {
	const attempts = 10
	for range attempts {
		r, err = typeset.Layout(written, size, width)
		var none *typeset.MissingError
		if !errors.As(err, &none) {
			return r, missing, err
		}
		if missing == "" {
			missing = string(none.Char)
		}
		written = strings.ReplaceAll(written, string(none.Char), " ")
	}
	r, err = typeset.Layout("", size, width)
	return r, missing, err
}
