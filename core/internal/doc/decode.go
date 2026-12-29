package doc

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Conava/dux-pdf/core/internal/pathname"
)

const (
	maxListed       = maxPages
	maxPoints       = 20000
	maxCoordinate   = 1e6
	minPageSide     = 3 // the smallest and the largest page PDF allows
	maxPageSide     = 14400
	maxTextBytes    = 64 << 10
	maxTextBoxRunes = 10000
)

type Env struct {
	State  *State
	Author string
	Now    time.Time
	Box    func(p *Page) (crop [4]float64, rotation int, err error)
	// Annots has each annotation at its index in the source page.
	Annots     func(p *Page) ([]FileAnnot, error)
	TextHeight func(a *Annot) (float64, error)
	// Form is that of the page's source, nil for none.
	Form func(p *Page) (*Form, error)
	// WholeForm is the same, but it goes further to read that of a damaged file.
	WholeForm func(p *Page) (*Form, error)
	Insert    func(from InsertFrom) (Insertion, error)
	// Copied is the page as it looked at that revision, nil when no state has it like that.
	Copied func(page string, rev int) *Page
	// Paint chooses the black boxes of a redaction. Without it each is as large as its area.
	Paint func(*RedactApply) error
}

const (
	KindBlank = "blank"
	KindFile  = "file"
	KindPages = "pages" // copies of pages the document has or had
)

type InsertFrom struct {
	Kind     string
	Size     Box // of the blank page; for a file that of the page before the new ones
	Path     string
	Password string
	Range    string
}

type Insertion struct {
	Source string
	Origin Origin
	Pages  []SourcePage
}

// Decode takes page coordinates and returns a complete operation, ready to be applied and recorded.
func Decode(raw []byte, env Env) (Operation, error) {
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return nil, newError(CodeInvalid, "operation: %v", err)
	}
	var op Operation
	var err error
	switch head.Type {
	case "annot.add":
		op, err = decodeAnnotAdd(raw, env)
	case "annot.update":
		op, err = decodeAnnotUpdate(raw, env)
	case "annot.delete":
		op, err = decodeAnnotDelete(raw, env)
	case "annot.clear":
		op, err = decodeAnnotClear(raw, env)
	case "pages.delete":
		op, err = decodePagesDelete(raw)
	case "pages.move":
		op, err = decodePagesMove(raw)
	case "pages.rotate":
		op, err = decodePagesRotate(raw)
	case "pages.insert":
		op, err = decodePagesInsert(raw, env)
	case "meta.set":
		op, err = decodeMetaSet(raw)
	case "redact.apply":
		op, err = decodeRedactApply(raw, env)
	case "form.fill":
		op, err = decodeFormFill(raw, env)
	case formReset:
		op, err = decodeFormReset(raw, env)
	default:
		err = newError(CodeInvalid, "unknown operation %q", head.Type)
	}
	if err != nil {
		return nil, err
	}
	return checked(op, env)
}

func checked(op Operation, env Env) (Operation, error) {
	if _, _, err := op.Apply(env.State, &IDs{}); err != nil {
		return nil, err
	}
	return op, nil
}

func strict(raw []byte, into any) error {
	if err := json.Unmarshal(raw, into, json.RejectUnknownMembers(true)); err != nil {
		return newError(CodeInvalid, "%v", err)
	}
	return nil
}

type wireFrame struct {
	Fill        *string  `json:"fill"`
	Border      *float64 `json:"border"`
	BorderColor *string  `json:"borderColor"`
	Radius      *float64 `json:"radius"`
}

type wireAnnot struct {
	Page     string       `json:"page"`
	Kind     Kind         `json:"kind"`
	Quads    [][8]float64 `json:"quads"`
	Strokes  [][]float64  `json:"strokes"`
	Rect     *[4]float64  `json:"rect"`
	Color    string       `json:"color"`
	Width    float64      `json:"width"`
	FontSize float64      `json:"fontSize"`
	Text     string       `json:"text"`
	Parent   string       `json:"parent"`
	wireFrame
}

func decodeAnnotAdd(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type   string      `json:"type"`
		Annots []wireAnnot `json:"annots"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	items := make([]PageAnnot, len(wire.Annots))
	for i, w := range wire.Annots {
		geometry, err := env.geometry(w.Page)
		if err != nil {
			return nil, err
		}
		annot := Annot{
			Kind: w.Kind, Color: w.Color, Width: w.Width, FontSize: w.FontSize, Text: w.Text,
			Rotation: geometry.turns(),
		}
		if err := annot.setFrame(w.wireFrame); err != nil {
			return nil, err
		}
		if w.Parent != "" {
			if w.Kind != Note || w.Rect != nil || w.Color != "" || w.Width != 0 || w.FontSize != 0 || w.Quads != nil || w.Strokes != nil {
				return nil, newError(CodeInvalid, "a reply takes its text and what it answers")
			}
			reply, err := newReply(env, w.Page, w.Parent)
			if err != nil {
				return nil, err
			}
			reply.Text, reply.Rotation = w.Text, annot.Rotation
			annot = reply
		}
		if w.Rect != nil {
			if !w.Kind.hasRect() {
				return nil, newError(CodeInvalid, "a %s takes no rect", w.Kind)
			}
			if annot.Rect, err = userRect(geometry, *w.Rect); err != nil {
				return nil, err
			}
		}
		for _, quad := range w.Quads {
			annot.Quads = append(annot.Quads, geometry.QuadToUser(quad))
		}
		for _, stroke := range w.Strokes {
			if len(stroke)%2 != 0 {
				return nil, newError(CodeInvalid, "a stroke ends in half a point")
			}
			for i := 0; i < len(stroke); i += 2 {
				stroke[i], stroke[i+1] = geometry.ToUser(stroke[i], stroke[i+1])
			}
			annot.Strokes = append(annot.Strokes, stroke)
		}
		items[i] = PageAnnot{Page: w.Page, Annot: annot}
	}
	return NewAnnotAdd(env, items)
}

func (a *Annot) setFrame(wire wireFrame) error {
	if wire == (wireFrame{}) {
		return nil
	}
	if a.Kind != TextBox {
		return newError(CodeInvalid, "a %s has no background or border", a.Kind)
	}
	if wire.Fill != nil {
		a.Fill = strings.ToLower(*wire.Fill)
	}
	if wire.Border != nil {
		a.Border = *wire.Border
	}
	if wire.BorderColor != nil {
		a.BorderColor = strings.ToLower(*wire.BorderColor)
		if a.BorderColor == "" {
			return newError(CodeInvalid, "a border needs a color")
		}
	}
	if wire.Radius != nil {
		a.Radius = *wire.Radius
	}
	return a.checkFrame()
}

func userRect(g Geometry, rect [4]float64) ([4]float64, error) {
	if !(rect[2] > 0 && rect[3] > 0) {
		return rect, newError(CodeInvalid, "a rect needs a width and a height")
	}
	return g.RectToUser(rect), nil
}

// The slices in items belong to the operation from then on.
func NewAnnotAdd(env Env, items []PageAnnot) (Operation, error) {
	for i := range items {
		annot := &items[i].Annot
		annot.Text = CleanText(annot.Text)
		if err := checkText(annot.Kind, annot.Text); err != nil {
			return nil, err
		}
		if annot.isBlank() {
			return nil, errBlank
		}
		if isBlankReply(annot) {
			return nil, errBlankReply
		}
		annot.ID = newID("a")
		annot.Color = strings.ToLower(annot.Color)
		if annot.Kind == Redact {
			if annot.Text != "" {
				return nil, newError(CodeInvalid, "a mark for redaction has no text")
			}
			annot.Color = RedactColor
		}
		if annot.Kind == TextBox {
			annot.Padding = TextBoxPadding
			if annot.BorderColor == "" {
				annot.BorderColor = annot.Color
			}
		}
		annot.Author = cleanLine(env.Author)
		annot.NM = NamePrefix + rand.Text()
		annot.Created = pdfTime(env.Now)
		annot.Modified = annot.Created
		annot.fitRect()
		if err := env.fitText(items[i].Page, annot); err != nil {
			return nil, err
		}
	}
	return checked(&AnnotAdd{Annots: items}, env)
}

// The operation has the result, so repeating it needs no fonts.
func (env Env) fitText(page string, a *Annot) error {
	if a.Kind != TextBox || !a.hasArea() {
		return nil
	}
	geometry, err := env.geometry(page)
	if err != nil {
		return err
	}
	height, err := env.TextHeight(a)
	if err != nil {
		return err
	}
	a.growTo(height, geometry.Crop)
	return nil
}

// Dates in a PDF have no fractions, so a date is the same after saving and reopening.
func pdfTime(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

func decodeAnnotUpdate(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type     string      `json:"type"`
		ID       string      `json:"id"`
		Text     *string     `json:"text"`
		Color    *string     `json:"color"`
		Width    *float64    `json:"width"`
		FontSize *float64    `json:"fontSize"`
		Rect     *[4]float64 `json:"rect"`
		Move     *[2]float64 `json:"move"`
		wireFrame
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	page, before, _, err := env.annot(wire.ID)
	if err != nil {
		return nil, err
	}
	can := before.Can()
	switch {
	case wire.Text == nil && wire.Color == nil && wire.Width == nil && wire.FontSize == nil &&
		wire.wireFrame == (wireFrame{}) && wire.Rect == nil && wire.Move == nil:
		return nil, newError(CodeInvalid, "nothing to change")
	case wire.Rect != nil && wire.Move != nil:
		return nil, newError(CodeInvalid, "both rect and move given")
	case wire.Text != nil && before.Kind == Redact,
		wire.Color != nil && !can.Color,
		wire.Width != nil && before.Kind != Ink,
		wire.FontSize != nil && before.Kind != TextBox,
		wire.Rect != nil && !can.Resize,
		wire.Move != nil && !can.Move:
		return nil, newError(CodeInvalid, "a %s can't be changed like that", before.Kind)
	}

	after := before
	// The text shown for editing was cleaned, so an untouched one compares equal only to the cleaned original.
	if wire.Text != nil && CleanText(*wire.Text) != CleanText(before.Text) {
		after.Text = CleanText(*wire.Text)
		if err := checkText(after.Kind, after.Text); err != nil {
			return nil, err
		}
		if after.isBlank() && !before.isBlank() {
			return nil, errBlank
		}
		if isBlankReply(&after) && !isBlankReply(&before) {
			return nil, errBlankReply
		}
	}
	if wire.Color != nil {
		after.Color = strings.ToLower(*wire.Color)
		if !isColor(after.Color) {
			return nil, newError(CodeInvalid, "%q is not a color", *wire.Color)
		}
	}
	if err := after.setFrame(wire.wireFrame); err != nil {
		return nil, err
	}
	if wire.Width != nil {
		after.Width = *wire.Width
	}
	if wire.FontSize != nil {
		after.FontSize = *wire.FontSize
	}
	if wire.Width != nil && !positive(after.Width) || wire.FontSize != nil && !positive(after.FontSize) {
		return nil, newError(CodeInvalid, "width or font size is out of range")
	}
	if wire.Rect != nil || wire.Move != nil {
		geometry, err := env.geometry(page.ID)
		if err != nil {
			return nil, err
		}
		if wire.Rect != nil {
			if after.Rect, err = userRect(geometry, *wire.Rect); err != nil {
				return nil, err
			}
		}
		if wire.Move != nil {
			x0, y0 := geometry.ToUser(0, 0)
			x, y := geometry.ToUser(wire.Move[0], wire.Move[1])
			after.move(x-x0, y-y0)
		}
	}
	if after.Width != before.Width {
		after.fitRect()
	}
	if wire.Rect != nil && !after.hasArea() {
		return nil, newError(CodeInvalid, "a rect needs a width and a height")
	}
	if wire.Rect != nil && after.Rect != before.Rect || after.Text != before.Text || after.FontSize != before.FontSize {
		if err := env.fitText(page.ID, &after); err != nil {
			return nil, err
		}
	}
	if (wire.Rect != nil || wire.Move != nil || before.within(maxCoordinate)) && !after.within(maxCoordinate) {
		return nil, newError(CodeInvalid, "annotation is too far from the page")
	}
	look := !after.looksLike(&before)
	if look {
		after.Line = nil
	}
	same := !look && after.Text == before.Text
	after.makeRecordable()
	after.Modified = pdfTime(env.Now)
	return &AnnotUpdate{Page: page.ID, Annot: after, Look: look, same: same}, nil
}

// A file may contain what JSON can't hold.
func (a *Annot) makeRecordable() {
	for _, text := range []*string{&a.Color, &a.Text, &a.Author, &a.NM, &a.State, &a.StateModel} {
		*text = strings.ToValidUTF8(*text, "\uFFFD")
	}
	a.Created = a.Created.UTC()
	if year := a.Created.Year(); year < 1 || year > 9999 {
		a.Created = time.Time{}
	}
}

func positive(size float64) bool { return size > 0 && size <= maxPageSide }

func decodeAnnotDelete(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type string   `json:"type"`
		IDs  []string `json:"ids"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	if len(wire.IDs) == 0 || len(wire.IDs) > maxListed {
		return nil, newError(CodeInvalid, "%d annotations to delete", len(wire.IDs))
	}
	d := deletion{listed: map[string]int{}}
	for _, id := range wire.IDs {
		page, _, originals, err := env.annot(id)
		if err != nil {
			return nil, err
		}
		d.add(page, id, originals)
	}
	return &d.op, nil
}

func decodeAnnotClear(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type string `json:"type"`
		Page string `json:"page"`
		Kind Kind   `json:"kind"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	switch wire.Kind {
	case "", Highlight, Underline, Strikeout, Note, Ink, TextBox, Redact, Other:
	default:
		return nil, newError(CodeInvalid, "no annotation is a %q", wire.Kind)
	}
	pages := env.State.Pages
	if wire.Page != "" {
		page := env.State.Page(wire.Page)
		if page == nil {
			return nil, newError(CodeNotFound, "no page %q", wire.Page)
		}
		pages = []*Page{page}
	}
	d := deletion{listed: map[string]int{}}
	unread := 0
	var failed error
	for _, page := range pages {
		originals, err := env.Annots(page)
		if err != nil {
			// One broken page must not keep the annotations of all others.
			failed = err
			unread++
			continue
		}
		annots := page.Annots(originals)
		for i := range annots {
			// Replies go with what they answer.
			if (wire.Kind == "" || annots[i].Kind == wire.Kind) && !annots[i].Patch() && !annots[i].IsReply() {
				d.add(page, annots[i].ID, originals)
			}
		}
	}
	if unread == len(pages) {
		return nil, failed
	}
	return &d.op, nil
}

type deletion struct {
	op     AnnotDelete
	listed map[string]int
}

func (d *deletion) add(page *Page, id string, originals []FileAnnot) {
	d.list(page, id, false)
	d.op.Annots[d.listed[id]].Along = false
	defer d.addedReplies(page)
	_, index, fromFile := splitFileAnnotID(id)
	if !fromFile {
		return
	}
	for parents := []int{index}; len(parents) > 0; parents = parents[1:] {
		for i := range originals {
			if originals[i].Parent == parents[0] && !page.isDeleted(i) && d.list(page, fileAnnotID(page.ID, i), true) {
				parents = append(parents, i)
			}
		}
	}
}

func (d *deletion) list(page *Page, id string, along bool) bool {
	if _, known := d.listed[id]; known {
		return false
	}
	d.listed[id] = len(d.op.Annots)
	d.op.Annots = append(d.op.Annots, AnnotRef{page.ID, id, along})
	return true
}

func decodePagesDelete(raw []byte) (Operation, error) {
	var wire struct {
		Type string `json:"type"`
		PagesDelete
	}
	err := strict(raw, &wire)
	return &wire.PagesDelete, err
}

// optionalID tells null from a field that isn't there.
type optionalID struct {
	given bool
	id    string
}

func (o *optionalID) UnmarshalJSON(raw []byte) error {
	o.given = true
	if string(raw) == `""` {
		return errors.New("id is empty")
	}
	return json.Unmarshal(raw, &o.id)
}

func decodePagesMove(raw []byte) (Operation, error) {
	var wire struct {
		Type   string     `json:"type"`
		Pages  []string   `json:"pages"`
		Before optionalID `json:"before"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	if !wire.Before.given {
		return nil, newError(CodeInvalid, "before is missing")
	}
	return &PagesMove{Pages: wire.Pages, Before: wire.Before.id}, nil
}

func decodePagesRotate(raw []byte) (Operation, error) {
	var wire struct {
		Type string `json:"type"`
		PagesRotate
	}
	err := strict(raw, &wire)
	return &wire.PagesRotate, err
}

func decodePagesInsert(raw []byte, env Env) (Operation, error) {
	var wire struct {
		Type  string     `json:"type"`
		After optionalID `json:"after"`
		From  struct {
			Kind     string        `json:"kind"`
			Size     *[2]float64   `json:"size"`
			Path     pathname.Path `json:"path"`
			Password string        `json:"password"`
			Range    string        `json:"range"`
			Pages    []pageLook    `json:"pages"`
		} `json:"from"`
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	from := InsertFrom{Kind: wire.From.Kind, Size: A4, Path: string(wire.From.Path), Password: wire.From.Password, Range: wire.From.Range}
	if !wire.After.given {
		return nil, newError(CodeInvalid, "after is missing")
	}
	if from.Kind == KindPages {
		if from.Path+from.Password+from.Range != "" || wire.From.Size != nil {
			return nil, newError(CodeInvalid, "from doesn't describe pages to copy")
		}
		return copyOfPages(env, wire.After.id, wire.From.Pages)
	}
	switch {
	case len(wire.From.Pages) > 0:
		return nil, newError(CodeInvalid, "only copies name pages")
	case from.Kind == KindBlank && from.Path+from.Password+from.Range != "",
		from.Kind == KindFile && (from.Path == "" || wire.From.Size != nil),
		from.Kind != KindBlank && from.Kind != KindFile:
		return nil, newError(CodeInvalid, "from doesn't describe a blank page or a file")
	}
	if wire.After.id != "" {
		page := env.State.Page(wire.After.id)
		if page == nil {
			return nil, newError(CodeNotFound, "no page %q", wire.After.id)
		}
		width, height := page.Size()
		from.Size = Box{min(max(width, minPageSide), maxPageSide), min(max(height, minPageSide), maxPageSide)}
	}
	if size := wire.From.Size; size != nil {
		if !(min(size[0], size[1]) >= minPageSide && max(size[0], size[1]) <= maxPageSide) {
			return nil, newError(CodeInvalid, "a page can't be %g by %g points", size[0], size[1])
		}
		from.Size = Box{size[0], size[1]}
	}
	insertion, err := env.Insert(from)
	if err != nil {
		return nil, err
	}
	op := &PagesInsert{After: wire.After.id, Source: insertion.Source, Origin: insertion.Origin}
	for _, page := range insertion.Pages {
		op.Pages = append(op.Pages, InsertedPage{ID: newID("p"), SourcePage: page})
	}
	return op, nil
}

func decodeMetaSet(raw []byte) (Operation, error) {
	var wire struct {
		Type string `json:"type"`
		MetaSet
	}
	if err := strict(raw, &wire); err != nil {
		return nil, err
	}
	op := &wire.MetaSet
	for _, value := range []*string{op.Title, op.Author, op.Subject, op.Keywords} {
		if value == nil {
			continue
		}
		if len(*value) > maxTextBytes {
			return nil, newError(CodeInvalid, "a property has more than %d bytes", maxTextBytes)
		}
		*value = cleanLine(*value)
	}
	return op, nil
}

func (env Env) geometry(pageID string) (Geometry, error) {
	page := env.State.Page(pageID)
	if page == nil {
		return Geometry{}, newError(CodeNotFound, "no page %q", pageID)
	}
	crop, rotation, err := env.Box(page)
	if err != nil {
		return Geometry{}, err
	}
	return page.Geometry(crop, rotation), nil
}

func (env Env) annot(id string) (page *Page, annot Annot, originals []FileAnnot, err error) {
	pageID, index, fromFile := splitFileAnnotID(id)
	if !fromFile {
		for _, p := range env.State.Pages {
			if i := slices.IndexFunc(p.Added, func(a Annot) bool { return a.ID == id }); i >= 0 {
				return p, p.Added[i], nil, nil
			}
		}
		return nil, Annot{}, nil, noAnnot(id)
	}
	page = env.State.Page(pageID)
	if page == nil {
		return nil, Annot{}, nil, noAnnot(id)
	}
	if originals, err = env.Annots(page); err != nil {
		return nil, Annot{}, nil, err
	}
	annot, ok := page.fileAnnot(originals, index)
	if !ok {
		return nil, Annot{}, nil, noAnnot(id)
	}
	return page, annot, originals, nil
}

// Text shown for editing has to pass through it too, or handing it back unchanged counts as a change.
func CleanText(text string) string {
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\t", " ").Replace(strings.ToValidUTF8(text, "\uFFFD"))
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

var (
	errBlank      = newError(CodeInvalid, "a text box needs text")
	errBlankReply = newError(CodeInvalid, "a reply needs text")
)

// Only new requests are held to it, since files and records may have blank ones.
func (a *Annot) isBlank() bool { return a.Kind == TextBox && strings.TrimSpace(a.Text) == "" }

func checkText(kind Kind, text string) error {
	if kind == TextBox && utf8.RuneCountInString(text) > maxTextBoxRunes {
		return newError(CodeInvalid, "a text box takes %d characters", maxTextBoxRunes)
	}
	if kind != TextBox && len(text) > maxTextBytes {
		return newError(CodeInvalid, "a comment takes %d bytes", maxTextBytes)
	}
	return nil
}

func cleanLine(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "\uFFFD"))
}

func isColor(color string) bool {
	return len(color) == 7 && color[0] == '#' && strings.Trim(color[1:], "0123456789abcdef") == ""
}
