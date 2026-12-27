package doc

import (
	"math"
	"slices"

	"github.com/Conava/dux-pdf/core/internal/pathname"
)

// An Operation holds everything it needs, ids and dates included, so applying it again to the same state gives the
// same result.
type Operation interface {
	Type() string
	// Apply leaves s alone, and returns s itself when nothing changed.
	Apply(s *State, ids *IDs) (*State, Change, error)
}

func newOperation(typ string) Operation {
	for _, op := range []Operation{
		&AnnotAdd{}, &AnnotUpdate{}, &AnnotDelete{},
		&PagesDelete{}, &PagesMove{}, &PagesRotate{}, &PagesInsert{},
		&MetaSet{}, &FormFill{}, &RedactApply{},
	} {
		if op.Type() == typ {
			return op
		}
	}
	return nil
}

type Change struct {
	Pages      bool // the page list, a size or a page's look is different
	Structure  bool // pages were added, removed, moved, rotated or redacted, which breaks a signature
	AnnotPages []string
	Meta       bool
	Fields     bool // only values of a form are different
	Created    []string
}

// IDs hands out page revisions. The ids of pages and annotations are fixed before, when the operation is made.
type IDs struct{ rev int }

func (ids *IDs) nextRev() int {
	ids.rev++
	return ids.rev
}

type AnnotAdd struct {
	Annots []PageAnnot `json:"annots"`
}

type PageAnnot struct {
	Page string `json:"page"`
	Annot
}

func (*AnnotAdd) Type() string { return "annot.add" }

func (op *AnnotAdd) Apply(s *State, ids *IDs) (*State, Change, error) {
	if len(op.Annots) == 0 || len(op.Annots) > maxListed {
		return nil, Change{}, newError(CodeInvalid, "%d annotations to add", len(op.Annots))
	}
	created := make([]string, len(op.Annots))
	for i := range op.Annots {
		if err := op.Annots[i].checkNew(); err != nil {
			return nil, Change{}, err
		}
		created[i] = op.Annots[i].ID
	}
	pages, added := byPage(op.Annots, func(a PageAnnot) (string, Annot) { return a.Page, a.Annot })
	at, err := s.find(pages)
	if err != nil {
		return nil, Change{}, err
	}
	rev := ids.nextRev()
	next := s.edit(at, func(p *Page) {
		p.Added = slices.Concat(p.Added, added[p.ID])
		p.Rev = rev
	})
	return next, Change{Pages: true, AnnotPages: pages, Created: created}, nil
}

func byPage[T, V any](items []T, split func(T) (page string, value V)) (pages []string, groups map[string][]V) {
	groups = map[string][]V{}
	for _, item := range items {
		page, value := split(item)
		if groups[page] == nil {
			pages = append(pages, page)
		}
		groups[page] = append(groups[page], value)
	}
	return pages, groups
}

type AnnotUpdate struct {
	Page  string `json:"page"`
	Annot Annot  `json:"annot"`
	Look  bool   `json:"look,omitzero"`
	same  bool   // nothing to do, so it never gets into a record
}

func (*AnnotUpdate) Type() string { return "annot.update" }

func (op *AnnotUpdate) Apply(s *State, ids *IDs) (*State, Change, error) {
	if !op.Annot.within(math.MaxFloat64) {
		return nil, Change{}, newError(CodeInvalid, "annotation %q has a number out of range", op.Annot.ID)
	}
	at, err := s.find([]string{op.Page})
	if err != nil {
		return nil, Change{}, err
	}
	found := false
	next := s.edit(at, func(p *Page) {
		if found = p.replace(op.Annot, op.Look); found && op.Look {
			p.Rev = ids.nextRev()
		}
	})
	if !found {
		return nil, Change{}, noAnnot(op.Annot.ID)
	}
	if op.same {
		return s, Change{}, nil
	}
	return next, Change{Pages: op.Look, AnnotPages: []string{op.Page}}, nil
}

// replace is for a page that isn't part of a state yet.
func (p *Page) replace(annot Annot, look bool) bool {
	page, index, fromFile := splitFileAnnotID(annot.ID)
	if !fromFile {
		i := slices.IndexFunc(p.Added, func(a Annot) bool { return a.ID == annot.ID })
		if i < 0 {
			return false
		}
		p.Added = slices.Clone(p.Added)
		p.Added[i] = annot
		return true
	}
	if page != p.ID || p.isDeleted(index) {
		return false
	}
	at, known := p.override(index)
	p.Changed = slices.Clone(p.Changed)
	if known {
		p.Changed[at].Annot = annot
		p.Changed[at].Look = p.Changed[at].Look || look
		return true
	}
	p.Changed = slices.Insert(p.Changed, at, Override{Index: index, Annot: annot, Look: look})
	return true
}

// Popups and replies that go with an annotation are in the list as well.
type AnnotDelete struct {
	Annots []AnnotRef `json:"annots"`
}

func (op *AnnotDelete) Matched() int {
	n := 0
	for _, ref := range op.Annots {
		if !ref.Along {
			n++
		}
	}
	return n
}

type AnnotRef struct {
	Page  string `json:"page"`
	ID    string `json:"id"`
	Along bool   `json:"along,omitzero"` // deleted only because the annotation it belongs to is
}

func (*AnnotDelete) Type() string { return "annot.delete" }

func (op *AnnotDelete) Apply(s *State, ids *IDs) (*State, Change, error) {
	if len(op.Annots) == 0 {
		return s, Change{}, nil
	}
	pages, deleted := byPage(op.Annots, func(ref AnnotRef) (string, string) { return ref.Page, ref.ID })
	at, err := s.find(pages)
	if err != nil {
		return nil, Change{}, err
	}
	rev, missing := ids.nextRev(), ""
	next := s.edit(at, func(p *Page) {
		if id := p.remove(deleted[p.ID]); id != "" {
			missing = id
		}
		p.Rev = rev
	})
	if missing != "" {
		return nil, Change{}, noAnnot(missing)
	}
	return next, Change{Pages: true, AnnotPages: pages}, nil
}

// remove is for a page that isn't part of a state yet. It returns the first id that isn't on the page.
func (p *Page) remove(ids []string) string {
	added := make(map[string]bool, len(p.Added))
	for i := range p.Added {
		added[p.Added[i].ID] = true
	}
	gone := map[string]bool{}
	for _, id := range ids {
		page, index, fromFile := splitFileAnnotID(id)
		if gone[id] || !fromFile && !added[id] || fromFile && (page != p.ID || p.isDeleted(index)) {
			return id
		}
		gone[id] = true
	}
	p.Added = slices.DeleteFunc(slices.Clone(p.Added), func(a Annot) bool { return gone[a.ID] })
	p.Changed = slices.DeleteFunc(slices.Clone(p.Changed), func(o Override) bool { return gone[fileAnnotID(p.ID, o.Index)] })
	p.Deleted = slices.Clone(p.Deleted)
	for id := range gone {
		if _, index, fromFile := splitFileAnnotID(id); fromFile {
			p.Deleted = append(p.Deleted, index)
		}
	}
	slices.Sort(p.Deleted)
	return ""
}

func noAnnot(id string) error { return newError(CodeNotFound, "no annotation %q", id) }

type PagesDelete struct {
	Pages []string `json:"pages"`
}

func (*PagesDelete) Type() string { return "pages.delete" }

func (op *PagesDelete) Apply(s *State, _ *IDs) (*State, Change, error) {
	at, err := s.find(op.Pages)
	if err != nil {
		return nil, Change{}, err
	}
	if len(at) == len(s.Pages) {
		return nil, Change{}, newError(CodeLastPage, "a document keeps at least one page")
	}
	_, rest := s.split(at)
	return s.with(rest), Change{Pages: true, Structure: true}, nil
}

// split takes ascending positions.
func (s *State) split(at []int) (picked, rest []*Page) {
	picked = make([]*Page, 0, len(at))
	rest = make([]*Page, 0, len(s.Pages))
	for i, p := range s.Pages {
		if len(at) > 0 && at[0] == i {
			picked, at = append(picked, p), at[1:]
			continue
		}
		rest = append(rest, p)
	}
	return picked, rest
}

// The pages keep the order they have in the document.
type PagesMove struct {
	Pages  []string `json:"pages"`
	Before string   `json:"before,omitempty"`
}

func (*PagesMove) Type() string { return "pages.move" }

func (op *PagesMove) Apply(s *State, _ *IDs) (*State, Change, error) {
	at, err := s.find(op.Pages)
	if err != nil {
		return nil, Change{}, err
	}
	target := len(s.Pages)
	if op.Before != "" {
		before, err := s.find([]string{op.Before})
		if err != nil {
			return nil, Change{}, err
		}
		target = before[0]
	}
	movedBefore, _ := slices.BinarySearch(at, target)
	moved, rest := s.split(at)
	pages := slices.Insert(rest, target-movedBefore, moved...)
	if slices.Equal(pages, s.Pages) {
		return s, Change{}, nil
	}
	return s.with(pages), Change{Pages: true, Structure: true}, nil
}

type PagesRotate struct {
	Pages []string `json:"pages"`
	By    int      `json:"by"` // degrees
}

func (*PagesRotate) Type() string { return "pages.rotate" }

func (op *PagesRotate) Apply(s *State, ids *IDs) (*State, Change, error) {
	if op.By != 90 && op.By != 180 && op.By != 270 {
		return nil, Change{}, newError(CodeInvalid, "pages can't be rotated by %d degrees", op.By)
	}
	at, err := s.find(op.Pages)
	if err != nil {
		return nil, Change{}, err
	}
	rev := ids.nextRev()
	next := s.edit(at, func(p *Page) {
		p.Rotation = (p.Rotation + op.By/90) % 4
		p.Rev = rev
	})
	// The rects of a page's annotations are different in page coordinates.
	return next, Change{Pages: true, Structure: true, AnnotPages: op.Pages}, nil
}

type PagesInsert struct {
	After  string         `json:"after,omitempty"`
	Source string         `json:"source"`
	Origin Origin         `json:"origin"`
	Pages  []InsertedPage `json:"pages"`
}

type Origin struct {
	Kind   string        `json:"kind"`
	Path   pathname.Path `json:"path,omitempty"`
	SHA256 string        `json:"sha256,omitempty"`
	Range  string        `json:"range,omitempty"`
}

// InsertedPage is a page of a source. A copy of a page of the document also has what was changed on it, and its own
// Source unless that is the one of the operation.
type InsertedPage struct {
	ID string `json:"id"`
	SourcePage
	Source   string     `json:"source,omitempty"`
	Rotation int        `json:"rotation,omitzero"`
	Added    []Annot    `json:"added,omitempty"`
	Changed  []Override `json:"changed,omitempty"`
	Deleted  []int      `json:"deleted,omitempty"`
	Redacted *Redacted  `json:"redacted,omitempty"`
}

type SourcePage struct {
	Index int `json:"index"`
	Box   Box `json:"box"`
}

func (*PagesInsert) Type() string { return "pages.insert" }

func (op *PagesInsert) Apply(s *State, ids *IDs) (*State, Change, error) {
	target := 0
	if op.After != "" {
		after, err := s.find([]string{op.After})
		if err != nil {
			return nil, Change{}, err
		}
		target = after[0] + 1
	}
	switch {
	case len(op.Pages) == 0:
		return nil, Change{}, newError(CodeInvalid, "no pages to insert")
	case len(s.Pages)+len(op.Pages) > maxPages:
		return nil, Change{}, newError(CodeTooMany, "a document has at most %d pages", maxPages)
	}
	rev := ids.nextRev()
	pages := make([]*Page, len(op.Pages))
	created := make([]string, len(op.Pages))
	taken := make(map[string]bool, len(s.Pages))
	for _, page := range s.Pages {
		taken[page.ID] = true
	}
	var annotated []string
	for i, page := range op.Pages {
		if page.Index < 0 || !page.Box.valid() {
			return nil, Change{}, newError(CodeInvalid, "page %d to insert has no usable size", page.Index)
		}
		if page.ID == "" || taken[page.ID] {
			return nil, Change{}, newError(CodeInvalid, "page id %q is empty or in use", page.ID)
		}
		taken[page.ID] = true
		if page.Redacted != nil {
			if err := page.Redacted.check(); err != nil {
				return nil, Change{}, err
			}
		}
		source := op.Source
		if page.Source != "" {
			source = page.Source
		}
		pages[i] = &Page{
			ID: page.ID, Source: source, Index: page.Index, Box: page.Box, Rev: rev,
			Rotation: page.Rotation, Added: page.Added, Changed: page.Changed, Deleted: page.Deleted, Redacted: page.Redacted,
		}
		created[i] = page.ID
		for _, annot := range page.Added {
			reserveID(annot.ID) // the ids of a copy's annotations are only in the record
		}
		if len(page.Added)+len(page.Changed) > 0 {
			annotated = append(annotated, page.ID)
		}
	}
	next := s.with(slices.Concat(s.Pages[:target], pages, s.Pages[target:]))
	next.strike(pages)
	return next, Change{Pages: true, Structure: true, AnnotPages: annotated, Created: created}, nil
}

func (b Box) valid() bool {
	return b.Width > 0 && b.Height > 0 && b.Width <= math.MaxFloat64 && b.Height <= math.MaxFloat64
}

type MetaSet struct {
	Title    *string `json:"title,omitzero"`
	Author   *string `json:"author,omitzero"`
	Subject  *string `json:"subject,omitzero"`
	Keywords *string `json:"keywords,omitzero"`
}

func (*MetaSet) Type() string { return "meta.set" }

func (op *MetaSet) Apply(s *State, _ *IDs) (*State, Change, error) {
	if *op == (MetaSet{}) {
		return nil, Change{}, newError(CodeInvalid, "no properties given")
	}
	next := *s
	for _, set := range []struct{ field, value *string }{
		{&next.Meta.Title, op.Title},
		{&next.Meta.Author, op.Author},
		{&next.Meta.Subject, op.Subject},
		{&next.Meta.Keywords, op.Keywords},
	} {
		if set.value != nil {
			*set.field = *set.value
		}
	}
	if next.Meta == s.Meta {
		return s, Change{}, nil
	}
	return &next, Change{Meta: true}, nil
}
