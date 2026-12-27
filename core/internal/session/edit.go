package session

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"sync"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/typeset"
)

func (s *Session) Edit(ctx context.Context, m Mutation, op []byte) (Result, error) {
	removed := 0
	m.Fill = doc.IsFill(op)
	result, err := s.change(ctx, m, func(env doc.Env) (doc.Operation, error) {
		read, unread := env.Annots, 0
		env.Annots = func(p *doc.Page) ([]doc.FileAnnot, error) {
			annots, err := read(p)
			if err != nil {
				unread++
			}
			return annots, err
		}
		decoded, err := doc.Decode(op, env)
		if err != nil {
			return nil, err
		}
		// Reading may have ended early, and then pages are missing from the operation.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if deletion, ok := decoded.(*doc.AnnotDelete); ok {
			removed = deletion.Matched()
			if unread > 0 {
				log.Warnf("annotations of %d pages of %s can't be read and stay", unread, s.ID)
			}
		}
		return decoded, nil
	})
	result.Removed = removed
	return result, err
}

// quads finds the selected text in user space.
func (s *Session) Markup(ctx context.Context, m Mutation, kind doc.Kind, color string, quads func() ([]doc.PageAnnot, error)) (Result, error) {
	switch kind {
	case doc.Highlight, doc.Underline, doc.Strikeout, doc.Redact:
	default:
		return Result{}, newError(CodeInvalid, "%q is no text markup", kind)
	}
	m.Highlight = kind == doc.Highlight
	return s.change(ctx, m, func(env doc.Env) (doc.Operation, error) {
		annots, err := quads()
		if err != nil {
			return nil, err
		}
		if len(annots) == 0 {
			return nil, newError(CodeInvalid, "no text is selected")
		}
		for i := range annots {
			annots[i].Kind, annots[i].Color = kind, color
		}
		return doc.NewAnnotAdd(env, annots)
	})
}

// change is Mutate for operations that may insert pages or draw. It closes the source of an insert that was refused,
// and the sources of steps that the history forgot because of op.
func (s *Session) change(ctx context.Context, m Mutation, build func(doc.Env) (doc.Operation, error)) (Result, error) {
	added := ""
	var before []string
	var drawn map[string][]byte
	result, err := s.Mutate(ctx, m, func(env doc.Env) (doc.Operation, error) {
		before = s.sourceIDs()
		env.Insert = func(from doc.InsertFrom) (doc.Insertion, error) {
			insertion, err := s.insert(ctx, from)
			added = insertion.Source
			return insertion, err
		}
		op, err := build(env)
		if err != nil {
			return nil, err
		}
		drawn, err = s.drawChanged(ctx, env.State, op)
		return op, err
	})
	switch {
	case err == nil && result.Rev != m.BaseRev:
		s.dropForgotten(before)
		s.keepLayers(drawn, result.Rev)
		if added != "" {
			s.findForm(added)
		}
	case added != "":
		s.DropSource(added)
	}
	return result, err
}

// remembered has the sources of all states that undo and redo can reach, each with the highest page index in use.
func (s *Session) remembered() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	used := map[string]int{}
	source, last := s.base, 0
	struck := map[string]int{} // which a save still looks for
	add := func(state *doc.State) {
		for _, page := range state.Struck {
			struck[page.Source] = max(struck[page.Source], page.Index)
		}
		for _, page := range state.Pages {
			// Neighbors mostly share a source, and there can be millions of pages to look at.
			if page.Source != source {
				used[source] = last
				source, last = page.Source, used[page.Source]
			}
			last = max(last, page.Index)
		}
	}
	add(s.history.State())
	// Stepping through a copy leaves the document where it is.
	back, forth := *s.history, *s.history
	for _, ok := back.Undo(); ok; _, ok = back.Undo() {
		add(back.State())
	}
	for _, ok := forth.Redo(); ok; _, ok = forth.Redo() {
		add(forth.State())
	}
	used[source] = last
	for source, page := range struck {
		used[source] = max(used[source], page)
	}
	return used
}

func (s *Session) sourceIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Keys(s.sources))
}

// The sources have to be from before the change just made: a newer one may belong to an insert that is still to be
// applied, while an older insert that wasn't applied yet is refused now.
func (s *Session) dropForgotten(before []string) {
	if len(before) < 2 {
		return
	}
	// A save reads the sources of a state that may be forgotten by now. The next change gets them then.
	if !s.saving.TryLock() {
		return
	}
	defer s.saving.Unlock()
	used := s.remembered()
	for _, id := range before {
		if _, ok := used[id]; !ok {
			if s.store.Dropped != nil {
				s.store.Dropped(s.Source(id))
			}
			s.DropSource(id)
		}
	}
}

// drawChanged refuses what can't be drawn and a page with too much on it, so that nothing the user made is missing
// later.
func (s *Session) drawChanged(ctx context.Context, state *doc.State, op doc.Operation) (map[string][]byte, error) {
	layers := map[string][]byte{}
	switch op := op.(type) {
	case *doc.AnnotAdd:
		for i := range op.Annots {
			layers[op.Annots[i].Page] = nil
		}
	case *doc.AnnotUpdate:
		if op.Look {
			layers[op.Page] = nil
		}
	case *doc.FormFill:
		for i := range op.Fields {
			for _, place := range op.Fields[i].Places {
				if place.Drawn {
					layers[place.Page] = nil
				}
			}
		}
	}
	if len(layers) == 0 {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	next, _, err := op.Apply(state, &doc.IDs{})
	if err != nil {
		return nil, err
	}
	for id := range layers {
		page := next.Page(id)
		file, err := s.filePage(ctx, engine.Interactive, page)
		if err != nil {
			return nil, err
		}
		_, draw := page.Layer()
		data, err := appearance.LayerWithin(ctx, maxLayerBytes, file.box.Crop, draw, page.Redacted.Black()...)
		if err != nil {
			return nil, DrawError(err)
		}
		if len(data) > maxLayerBytes {
			return nil, newError(engine.CodeTooLarge, "the annotations of page %s take %d bytes to draw", id, len(data))
		}
		layers[id] = data
	}
	return layers, nil
}

// The first tile then doesn't have to make the layers again.
func (s *Session) keepLayers(layers map[string][]byte, rev int) {
	now := s.Snapshot()
	if now.Rev != rev {
		return
	}
	for id, data := range layers {
		drawnLayers.put(s.ctx, look{id, now.State.Page(id).Rev}, data)
	}
}

func DrawError(err error) error {
	if errors.Is(err, appearance.ErrTooLarge) || errors.Is(err, typeset.ErrTooLong) || errors.Is(err, typeset.ErrTooManyPictures) {
		return newError(engine.CodeTooLarge, "%v", err)
	}
	return err
}

// undrawable makes the page show an error instead of a picture that lacks what the user made.
var undrawable = []byte("the annotations can't be drawn")

func (s *Session) layer(page *doc.Page) (hide []int, layer []byte) {
	hide, draw := page.Layer()
	black := page.Redacted.Black()
	if len(draw)+len(black) == 0 {
		return hide, nil
	}
	key := look{page.ID, page.Rev}
	if data := drawnLayers.get(key); data != nil {
		return hide, data
	}
	file, err := s.filePage(s.ctx, engine.Interactive, page)
	if err != nil {
		log.Warnf("box of page %s: %v", page.ID, err)
		return hide, undrawable
	}
	data, err := appearance.LayerWithin(s.ctx, math.MaxInt, file.box.Crop, draw, black...)
	if err != nil {
		if s.ctx.Err() == nil {
			log.Errorf("annotations of page %s: %v", page.ID, err)
		}
		return hide, undrawable
	}
	return hide, drawnLayers.put(s.ctx, key, data)
}

// withoutReplies hides the replies of the file, which no app draws. later has them for a page that must be loaded first.
func (s *Session) withoutReplies(page *doc.Page, hide []int) (all []int, later func() []int) {
	if file := s.knownPage(page); file != nil {
		return slices.Compact(slices.Sorted(slices.Values(slices.Concat(hide, page.Replies(file.annots))))), nil
	}
	return hide, func() []int {
		file, err := s.filePage(s.ctx, engine.Interactive, page)
		if err != nil {
			return nil // drawn as it is
		}
		return page.Replies(file.annots)
	}
}

// Page ids are unique in the process.
type look struct {
	page string
	rev  int
}

const (
	maxLayerBytes = 32 << 20 // of one page
	// The pages on screen have to fit, or every tile makes its layer again.
	maxCachedLayers = 4 * maxLayerBytes
)

// drawnLayers is shared by all documents, so the limit holds for the app.
var drawnLayers layerCache

type layerCache struct {
	mu   sync.Mutex
	list []cachedLayer // most recently used last
	size int
}

type cachedLayer struct {
	look
	data   []byte
	forget func() bool // stops waiting for the document to close
}

func (c *layerCache) get(key look) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.find(key)
}

func (c *layerCache) find(key look) []byte {
	i := slices.IndexFunc(c.list, func(l cachedLayer) bool { return l.look == key })
	if i < 0 {
		return nil
	}
	found := c.list[i]
	c.list = append(slices.Delete(c.list, i, i+1), found)
	return found.data
}

// put keeps data until open ends. It returns an equal layer when another request was faster: the engine recognizes
// layers by their address.
func (c *layerCache) put(open context.Context, key look, data []byte) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if known := c.find(key); known != nil {
		return known
	}
	forget := context.AfterFunc(open, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.drop(slices.IndexFunc(c.list, func(l cachedLayer) bool { return l.look == key }))
	})
	c.list = append(c.list, cachedLayer{key, data, forget})
	c.size += len(data)
	for c.size > maxCachedLayers && len(c.list) > 1 {
		c.drop(0)
	}
	return data
}

func (c *layerCache) drop(i int) {
	if i < 0 {
		return
	}
	c.list[i].forget()
	c.size -= len(c.list[i].data)
	c.list = slices.Delete(c.list, i, i+1)
}
