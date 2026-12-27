// Package doc holds a document as a list of pages and changes it through operations. A file that was opened stays as
// it is: pages point into it, and overrides change its annotations.
package doc

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
)

const maxPages = 20000

var A4 = Box{Width: 595.28, Height: 841.89}

// Nothing in a State changes once it was returned, so any goroutine may read it. States share their pages.
type State struct {
	Pages []*Page
	Meta  Meta
	// Emptied are the fields that were redacted, also when no page has them any more.
	Emptied []Emptied
	// Struck are the pages of sources that something was redacted on, also when the document has none of them any more.
	// Other pages of the source can still lead to what was on them.
	Struck []StruckPage
}

type Meta struct {
	Title, Author, Subject, Keywords string
}

// Box is in points, as the file displays the page.
type Box struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type Page struct {
	ID string
	// Source may be replaced by one made from it, which must keep the page's annotations at their indexes.
	Source   string
	Index    int
	Rotation int // quarter turns clockwise, added to those in the source
	Box      Box
	Rev      int // a new number when the look changes, the old one after undo
	Redacted *Redacted

	Added   []Annot
	Changed []Override
	Deleted []int // indexes in the source, ascending
}

type Override struct {
	Index int   `json:"index"`
	Annot Annot `json:"annot"`
	Look  bool  `json:"look,omitzero"` // the original must not be drawn any more
}

// ids are the page ids to use again, nil for new ones.
func NewState(source string, boxes []Box, meta Meta, ids []string) (*State, error) {
	if ids == nil {
		ids = make([]string, len(boxes))
		for i := range ids {
			ids[i] = newID("p")
		}
	}
	if len(ids) != len(boxes) {
		return nil, newError(CodeInvalid, "%d ids for %d pages", len(ids), len(boxes))
	}
	s := &State{Pages: make([]*Page, len(boxes)), Meta: meta}
	taken := make(map[string]bool, len(ids))
	for i, id := range ids {
		if id == "" || taken[id] {
			return nil, newError(CodeInvalid, "page id %q is empty or given twice", id)
		}
		taken[id] = true
		reserveID(id)
		s.Pages[i] = &Page{ID: id, Source: source, Index: i, Box: boxes[i], Rev: 1}
	}
	return s, nil
}

func (s *State) Page(id string) *Page {
	for _, p := range s.Pages {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// find returns ascending positions.
func (s *State) find(ids []string) ([]int, error) {
	if len(ids) == 0 {
		return nil, newError(CodeInvalid, "no pages given")
	}
	missing := make(map[string]bool, len(ids))
	for _, id := range ids {
		if missing[id] {
			return nil, newError(CodeInvalid, "page %q is given twice", id)
		}
		missing[id] = true
	}
	at := make([]int, 0, len(ids))
	for i, p := range s.Pages {
		if missing[p.ID] {
			at = append(at, i)
			delete(missing, p.ID)
		}
	}
	for id := range missing {
		return nil, newError(CodeNotFound, "no page %q", id)
	}
	return at, nil
}

// with has other pages and is the same else.
func (s *State) with(pages []*Page) *State {
	next := *s
	next.Pages = pages
	return &next
}

func (s *State) edit(at []int, change func(p *Page)) *State {
	next := *s
	next.Pages = slices.Clone(s.Pages)
	for _, i := range at {
		page := *s.Pages[i]
		change(&page)
		next.Pages[i] = &page
	}
	return &next
}

func (p *Page) Size() (width, height float64) {
	if p.Rotation%2 != 0 {
		return p.Box.Height, p.Box.Width
	}
	return p.Box.Width, p.Box.Height
}

func (p *Page) Geometry(crop [4]float64, rotation int) Geometry {
	return Geometry{Crop: crop, Rotation: rotation + p.Rotation}
}

func (p *Page) Annots(originals []FileAnnot) []Annot {
	list := make([]Annot, 0, len(originals)+len(p.Added))
	for index := range originals {
		if annot, ok := p.fileAnnot(originals, index); ok {
			list = append(list, annot)
		}
	}
	return append(list, p.Added...)
}

func (p *Page) fileAnnot(originals []FileAnnot, index int) (Annot, bool) {
	if index >= len(originals) || originals[index].Kind == "" || p.isDeleted(index) {
		return Annot{}, false
	}
	if at, ok := p.override(index); ok {
		return p.Changed[at].Annot, true
	}
	annot := originals[index].Annot
	annot.ID = fileAnnotID(p.ID, index)
	if parent := threadParent(originals, index); parent >= 0 && !p.isDeleted(parent) {
		annot.Parent = fileAnnotID(p.ID, parent)
	}
	return annot, true
}

func (p *Page) isDeleted(index int) bool {
	_, ok := slices.BinarySearch(p.Deleted, index)
	return ok
}

func (p *Page) override(index int) (at int, ok bool) {
	return slices.BinarySearchFunc(p.Changed, index, func(o Override, index int) int { return o.Index - index })
}

// hide lists the annotations of the source to leave out, draw those to put on top.
func (p *Page) Layer() (hide []int, draw []Annot) {
	hide = slices.Clone(p.Deleted)
	for _, o := range p.Changed {
		if o.Look {
			hide = append(hide, o.Index)
			if o.Annot.Field == nil || !o.Annot.Field.Hidden {
				draw = append(draw, o.Annot)
			}
		}
	}
	slices.Sort(hide)
	for _, a := range p.Added {
		if !a.IsReply() {
			draw = append(draw, a)
		}
	}
	return hide, draw
}

// lastID counts for all documents, since ids are unique in the process. It starts at a random number, so the ids of a
// document from another process are free here too.
var lastID atomic.Int64

func init() { lastID.Store(rand.Int64N(1 << 48)) }

// maxID leaves enough numbers above it that the count can't overflow.
const maxID = 1 << 62

func newID(prefix string) string {
	return prefix + strconv.FormatInt(lastID.Add(1), 10)
}

// newID must not hand out an id that came from a record.
func reserveID(id string) {
	number, err := strconv.ParseInt(strings.TrimLeft(id, "pa"), 10, 64)
	if err != nil || number > maxID {
		return
	}
	for last := lastID.Load(); last < number; last = lastID.Load() {
		if lastID.CompareAndSwap(last, number) {
			return
		}
	}
}

// The index in the source never changes.
func fileAnnotID(page string, index int) string {
	return page + "a" + strconv.Itoa(index)
}

func splitFileAnnotID(id string) (page string, index int, ok bool) {
	i := strings.LastIndexByte(id, 'a')
	if i < 1 {
		return "", 0, false
	}
	number, err := strconv.ParseUint(id[i+1:], 10, 31)
	if err != nil {
		return "", 0, false
	}
	return id[:i], int(number), true
}
