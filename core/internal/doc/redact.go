package doc

import (
	"math"
	"slices"
)

// RedactColor is that of the outline of a mark.
const RedactColor = "#b3261e"

const maxAreas = 10_000 // on one page

// Redacted says which areas of a page are gone. Nothing in it changes once a page has it.
type Redacted struct {
	Areas [][4]float64 `json:"areas"` // in user space: left, bottom, right, top
	// Picture says that the page becomes a picture, since only the content in the areas can't be removed.
	Picture bool `json:"picture,omitzero"`
}

// Black returns the areas, which are drawn black.
func (r *Redacted) Black() [][4]float64 {
	if r == nil {
		return nil
	}
	return r.Areas
}

// StruckPage is a page of a source.
type StruckPage struct {
	Source string
	Index  int
	Areas  [][4]float64 // of all copies of the page
}

func (s *State) strike(pages []*Page) {
	s.Struck = slices.Clone(s.Struck)
	for _, page := range pages {
		if page.Redacted == nil {
			continue
		}
		at := slices.IndexFunc(s.Struck, func(p StruckPage) bool { return p.Source == page.Source && p.Index == page.Index })
		if at < 0 {
			s.Struck = append(s.Struck, StruckPage{page.Source, page.Index, page.Redacted.Areas})
			continue
		}
		known := map[[4]float64]bool{}
		for _, area := range s.Struck[at].Areas {
			known[area] = true
		}
		more := slices.DeleteFunc(slices.Clone(page.Redacted.Areas), func(area [4]float64) bool { return known[area] })
		s.Struck[at].Areas = slices.Concat(s.Struck[at].Areas, more)
	}
}

func (r *Redacted) with(more Redacted) *Redacted {
	if r == nil {
		return &more
	}
	return &Redacted{Areas: slices.Concat(r.Areas, more.Areas), Picture: r.Picture || more.Picture}
}

func (r *Redacted) check() error {
	if len(r.Areas) == 0 {
		return newError(CodeInvalid, "nothing is marked on a page to redact")
	}
	if len(r.Areas) > maxAreas {
		return newError(CodeTooMany, "a page has more than %d areas to redact", maxAreas)
	}
	for _, area := range r.Areas {
		if !rectHasArea(area) || slices.ContainsFunc(area[:], func(n float64) bool { return !(math.Abs(n) <= maxCoordinate) }) {
			return newError(CodeInvalid, "an area to redact has no usable place")
		}
	}
	return nil
}

// Covers says whether a box is in one of the areas by more than its edge, since lines of text overlap a little.
func (r *Redacted) Covers(box [4]float64) bool {
	if r == nil {
		return false
	}
	const edge = 2.0
	deep := func(low, high, areaLow, areaHigh float64) bool {
		common := min(high, areaHigh) - max(low, areaLow)
		return common >= min(edge, (high-low)/4, (areaHigh-areaLow)/4)
	}
	return slices.ContainsFunc(r.Areas, func(area [4]float64) bool {
		return deep(box[0], box[2], area[0], area[2]) && deep(box[1], box[3], area[1], area[3])
	})
}

func (r *Redacted) coversAnnot(a *FileAnnot) bool {
	if a.Kind == "" && a.Parent >= 0 {
		return false // a popup goes with its annotation, wherever it is
	}
	switch a.Kind {
	case Highlight, Underline, Strikeout, Redact:
		return slices.ContainsFunc(a.marked(), r.Covers)
	}
	return r.Covers(a.Rect)
}

// marked returns the boxes of a mark.
func (a *Annot) marked() (areas [][4]float64) {
	for _, quad := range a.Quads {
		if quadHasArea(quad) {
			areas = append(areas, bounds(quad[:]))
		}
	}
	if len(areas) == 0 {
		areas = [][4]float64{a.Rect}
	}
	return areas
}

// RedactApply removes for good what is in areas of pages. The file that was opened still has it until the document is
// saved.
type RedactApply struct {
	Pages   []RedactedPage  `json:"pages"`
	Fields  []RedactedField `json:"fields,omitempty"`
	results int             // see Lost
}

type RedactedPage struct {
	Page string `json:"page"`
	Redacted
	Annots []string `json:"annots,omitempty"` // the marks and what else is in the areas, with popups and answers
}

func (*RedactApply) Type() string { return "redact.apply" }

func (op *RedactApply) Apply(s *State, ids *IDs) (*State, Change, error) {
	pages := make([]string, len(op.Pages))
	byID := make(map[string]*RedactedPage, len(op.Pages))
	for i := range op.Pages {
		page := &op.Pages[i]
		if err := page.check(); err != nil {
			return nil, Change{}, err
		}
		pages[i], byID[page.Page] = page.Page, page
	}
	at, err := s.find(pages)
	if err != nil {
		return nil, Change{}, err
	}
	rev, missing := ids.nextRev(), ""
	next := s.edit(at, func(p *Page) {
		with := byID[p.ID]
		if id := p.remove(with.Annots); id != "" {
			missing = id
		}
		p.Redacted = p.Redacted.with(with.Redacted)
		p.Rev = rev
	})
	if missing != "" {
		return nil, Change{}, noAnnot(missing)
	}
	next.strike(next.Pages)
	change := Change{Pages: true, Structure: true, AnnotPages: pages}
	if err := next.empty(op.Fields); err != nil || len(op.Fields) == 0 {
		return next, change, err
	}
	fields := make([]FilledField, len(op.Fields))
	for i := range op.Fields {
		fields[i] = op.Fields[i].FilledField
	}
	next, filled, err := next.fill(fields, rev)
	if err != nil {
		return nil, Change{}, err
	}
	for _, page := range filled {
		if byID[page] == nil {
			change.AnnotPages = append(change.AnnotPages, page)
		}
	}
	return next, change, nil
}

// NewRedactApply redacts what is marked. All pages that show the same page of a file lose the areas marked on one of
// them. asPicture says which of them become pictures, by their ids.
func NewRedactApply(env Env, asPicture []string) (*RedactApply, error) {
	type place struct {
		source string
		index  int
	}
	marks, areas := map[string][]string{}, map[place][][4]float64{}
	for _, page := range env.State.Pages {
		originals, err := env.Annots(page)
		if err != nil {
			return nil, err // it may have marks
		}
		annots := page.Annots(originals)
		for i := range annots {
			if annots[i].Kind == Redact {
				at := place{page.Source, page.Index}
				marks[page.ID] = append(marks[page.ID], annots[i].ID)
				areas[at] = append(areas[at], annots[i].marked()...)
			}
		}
	}
	op := &RedactApply{}
	for _, page := range env.State.Pages {
		found := areas[place{page.Source, page.Index}]
		if len(found) == 0 {
			continue
		}
		originals, err := env.Annots(page)
		if err != nil {
			return nil, err
		}
		redacted := RedactedPage{Page: page.ID, Redacted: Redacted{Areas: found, Picture: slices.Contains(asPicture, page.ID)}}
		redacted.Annots = page.under(&redacted.Redacted, marks[page.ID], originals)
		op.Pages = append(op.Pages, redacted)
	}
	if len(op.Pages) == 0 {
		return nil, newError(CodeInvalid, "nothing is marked for redaction")
	}
	for _, id := range asPicture {
		if !slices.ContainsFunc(op.Pages, func(p RedactedPage) bool { return p.Page == id }) {
			return nil, newError(CodeInvalid, "page %q has nothing to redact", id)
		}
	}
	return op, env.emptied(op)
}

// under returns the ids of all that goes from the page with the areas: marks, annotations, links and places of fields.
func (p *Page) under(areas *Redacted, marks []string, originals []FileAnnot) (ids []string) {
	d := deletion{listed: map[string]int{}}
	for _, id := range marks {
		d.add(p, id, originals)
	}
	for index := range originals {
		if p.isDeleted(index) {
			continue
		}
		found := originals[index]
		if at, ok := p.override(index); ok {
			found.Annot = p.Changed[at].Annot
		}
		if areas.coversAnnot(&found) {
			d.add(p, fileAnnotID(p.ID, index), originals)
		}
	}
	for i := range p.Added {
		if areas.coversAnnot(&FileAnnot{Annot: p.Added[i], Parent: -1}) {
			d.add(p, p.Added[i].ID, originals)
		}
	}
	for _, ref := range d.op.Annots {
		ids = append(ids, ref.ID)
	}
	return ids
}

func decodeRedactApply(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type    string   `json:"type"`
		Picture []string `json:"picture"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	return NewRedactApply(env, wire.Picture)
}
