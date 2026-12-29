package session

import (
	"context"
	"maps"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/duxlabs-dev/dux-go/log"

	"github.com/Conava/dux-pdf/core/internal/appearance"
	"github.com/Conava/dux-pdf/core/internal/doc"
	"github.com/Conava/dux-pdf/core/internal/engine"
	"github.com/Conava/dux-pdf/core/internal/pathname"
	"github.com/Conava/dux-pdf/core/internal/pdfwrite"
	"github.com/Conava/dux-pdf/core/internal/tiles"
)

const (
	maxComment   = 64 << 10 // of one that goes to the UI
	maxURI       = 8 << 10
	scanInterval = 100 * time.Millisecond
	scanItems    = 200
	maxKept      = 64 << 20 // of a source's pages; what is dropped is read again when needed
)

type source struct {
	file *engine.Source

	mu    sync.Mutex
	pages map[int]*filePage
	kept  int
	boxes map[int]engine.PageBox // of link targets
	// noContents is set once it is known that the file has no table of contents.
	noContents bool
	// report is what the file is compared with after a save, nil before the first one.
	report *pdfwrite.Report
	// marks has the areas of marks for redaction, once they were needed.
	marks *map[int]map[int][][4]float64
	// boxes has what PDFium can't read of text boxes, once it was needed.
	entries *map[int]map[int]engine.BoxEntries
	// whole is the form of a damaged file, once it was needed.
	whole *doc.Form
	form  *formReading // nil until somebody needs it
}

type filePage struct {
	box    engine.PageBox
	annots []doc.FileAnnot
	links  []engine.Link
}

func (p *filePage) size() int {
	bytes := 0
	for i := range p.annots {
		a := &p.annots[i]
		bytes += 256 + 8*(len(a.Dash)+len(a.Line)) + len(a.Extra().Ending) + len(a.Text) + len(a.Author) + len(a.NM) + len(a.State) +
			len(a.StateModel) + 64*len(a.Quads)
		for _, stroke := range a.Strokes {
			bytes += 24 + 8*len(stroke)
		}
	}
	for i := range p.links {
		bytes += 96 + len(p.links[i].URI)
	}
	return bytes
}

// knownPage is nil for a page that wasn't read yet.
func (s *Session) knownPage(page *doc.Page) *filePage {
	s.mu.Lock()
	src := s.sources[page.Source]
	s.mu.Unlock()
	if src == nil {
		return nil
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	return src.pages[page.Index]
}

func (s *Session) filePage(ctx context.Context, prio engine.Priority, page *doc.Page) (*filePage, error) {
	s.mu.Lock()
	src := s.sources[page.Source]
	s.mu.Unlock()
	if src == nil {
		return nil, noDocument(s.ID)
	}
	src.mu.Lock()
	known := src.pages[page.Index]
	src.mu.Unlock()
	if known != nil {
		return known, nil
	}
	read, found := make(chan *filePage, 1), make(chan []engine.RawAnnot, 1)
	err := s.store.Engine.With(ctx, src.file, prio, func(d engine.Doc) error {
		box, err := d.Box(page.Index)
		if err != nil {
			return err
		}
		raw, err := d.Annots(page.Index)
		if err != nil {
			return err
		}
		links, err := d.Links(page.Index)
		if err != nil {
			return err
		}
		read <- &filePage{box: box, links: links}
		found <- raw
		return nil
	})
	if err != nil {
		return nil, err
	}
	fresh, raw := <-read, <-found
	if err := s.readBoxes(ctx, src, page.Index, raw); err != nil {
		return nil, err
	}
	fresh.annots = fileAnnots(raw, fresh.box.Rotation)
	if err := s.readMarks(ctx, src, page.Index, fresh.annots); err != nil {
		return nil, err
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if known := src.pages[page.Index]; known != nil {
		return known, nil
	}
	size := fresh.size()
	if src.kept+size > maxKept {
		clear(src.pages)
		src.kept = 0
	}
	src.pages[page.Index] = fresh
	src.kept += size
	return fresh, nil
}

// readBoxes completes callouts and cloudy text boxes. Without their entries they are as PDFium sees them.
func (s *Session) readBoxes(ctx context.Context, src *source, page int, raw []engine.RawAnnot) error {
	needed := func(a engine.RawAnnot) bool { return a.Subtype == "FreeText" && a.NeedsEntries }
	if !slices.ContainsFunc(raw, needed) {
		return nil
	}
	src.mu.Lock()
	entries := src.entries
	src.mu.Unlock()
	if entries == nil {
		found, err := pdfwrite.Boxes(ctx, src.file.Reader(), src.file.Password())
		// PDFium reads more damaged files than pdfcpu, and what it writes anew keeps the order of the annotations.
		if err != nil && ctx.Err() == nil {
			if data, failed := s.putTogether(ctx, src.file); failed == nil {
				found, err = pdfwrite.Boxes(ctx, data, src.file.Password())
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			log.Warnf("%s: the lines and borders of text boxes can't be read", s.ID)
		}
		entries = &found
		src.mu.Lock()
		src.entries = entries
		src.mu.Unlock()
	}
	for i := range raw {
		if e, ok := (*entries)[page][i]; ok && needed(raw[i]) {
			engine.ApplyBoxEntries(&raw[i], &e)
		}
	}
	return nil
}

func extrasOf(r *engine.RawAnnot) *doc.Extras {
	extras := doc.Extras{Knee: r.Knee, Ending: r.Ending, EndingFill: r.EndingFill, Cloud: r.Cloud}
	if extras == (doc.Extras{}) {
		return nil
	}
	return &extras
}

// The kinds with more than a comment to edit. The unlisted ones have an empty kind.
var kinds = map[string]doc.Kind{
	"Highlight": doc.Highlight, "Underline": doc.Underline, "StrikeOut": doc.Strikeout,
	"Text": doc.Note, "Ink": doc.Ink, "FreeText": doc.TextBox, "Redact": doc.Redact,
	"Popup": "", "Link": "", "Widget": "", "": "",
}

func fileAnnots(raw []engine.RawAnnot, rotation int) []doc.FileAnnot {
	annots := make([]doc.FileAnnot, len(raw))
	for i, r := range raw {
		kind, known := kinds[r.Subtype]
		shape := ""
		if !known {
			kind, shape = doc.Other, r.Subtype
		}
		if r.Subtype == doc.ShapeOfField {
			shape = r.Subtype
		}
		upright := rotation
		if r.Upright != nil {
			upright = *r.Upright
		}
		annots[i] = doc.FileAnnot{Parent: r.Parent, Annot: doc.Annot{
			Kind: kind, Shape: shape, Rect: r.Rect, Quads: r.Quads, Strokes: r.Strokes, Color: r.Color, Width: r.Width,
			FontSize: r.FontSize, Fill: r.Fill, Border: r.Border, Padding: r.Padding,
			BorderColor: r.BorderColor, Radius: r.Radius, Dash: r.Dash, Tip: r.Tip, Line: r.Line,
			Extras: extrasOf(&r), Rotation: upright, Text: r.Text, Author: r.Author, NM: r.Name,
			Group: r.Group, State: r.State, StateModel: r.StateModel, Created: r.Created, Modified: r.Modified, Covers: r.Covers && !r.Remark && r.Parent < 0,
		}}
	}
	// a reply, or a popup with words of its own, makes the shape something to read
	for i, r := range raw {
		if r.Parent >= 0 && r.Parent < len(annots) && (annots[i].Kind != "" || r.Remark) {
			annots[r.Parent].Covers = false
		}
	}
	return annots
}

func (s *Session) env(ctx context.Context, state *doc.State) doc.Env {
	return doc.Env{
		State:  state,
		Author: s.store.author(),
		Now:    time.Now(),
		Box: func(p *doc.Page) ([4]float64, int, error) {
			page, err := s.filePage(ctx, engine.Interactive, p)
			if err != nil {
				return [4]float64{}, 0, err
			}
			return page.box.Crop, page.box.Rotation, nil
		},
		Annots: func(p *doc.Page) ([]doc.FileAnnot, error) {
			page, err := s.filePage(ctx, engine.Interactive, p)
			if err != nil {
				return nil, err
			}
			return page.annots, nil
		},
		Form:      func(p *doc.Page) (*doc.Form, error) { return s.formOf(ctx, p.Source) },
		WholeForm: func(p *doc.Page) (*doc.Form, error) { return s.wholeForm(ctx, p.Source) },
		TextHeight: func(a *doc.Annot) (float64, error) {
			height, err := appearance.TextHeight(a)
			return height, DrawError(err)
		},
		Paint: func(op *doc.RedactApply) error { return s.paint(ctx, state, op) },
	}
}

type Annot struct {
	ID          string       `json:"id"`
	Page        string       `json:"page"`
	Kind        doc.Kind     `json:"kind"`
	Rect        [4]float64   `json:"rect"` // x, y, width, height
	Quads       [][8]float64 `json:"quads,omitempty"`
	Strokes     [][]float64  `json:"strokes,omitempty"`
	Color       string       `json:"color"`
	Width       float64      `json:"width,omitempty"`
	FontSize    float64      `json:"fontSize,omitempty"`
	Fill        *string      `json:"fill,omitempty"` // from here to Turns only for text boxes, and always there
	Border      *float64     `json:"border,omitempty"`
	BorderColor *string      `json:"borderColor,omitempty"`
	Radius      *float64     `json:"radius,omitempty"`
	Dash        []float64    `json:"dash,omitempty"`    // lengths of the border's dashes and gaps, always an even number
	Padding     *float64     `json:"padding,omitempty"` // from Rect to the middle of the border
	Turns       *int         `json:"turns,omitempty"`   // quarter turns clockwise of the text on the page as shown
	Callout     []float64    `json:"callout,omitempty"` // its line from the tip on, or only the tip when it leads straight to the box
	Drawn       []float64    `json:"drawn,omitempty"`   // the line as another app drew it, until it is drawn here
	Ending      string       `json:"ending,omitempty"`
	EndingFill  string       `json:"endingFill,omitempty"`
	Cloud       float64      `json:"cloud,omitempty"`
	Text        string       `json:"text"`
	Parent      string       `json:"parent,omitempty"` // the annotation this one is a reply to
	State       string       `json:"state,omitempty"`  // a status of another app, like Accepted
	StateModel  string       `json:"stateModel,omitempty"`
	Author      string       `json:"author"`
	Created     time.Time    `json:"created,omitzero"`
	Modified    time.Time    `json:"modified,omitzero"`
	Foreign     bool         `json:"foreign"`
	Shape       string       `json:"shape,omitempty"` // the PDF subtype, only for the kind "other"
	Patch       bool         `json:"patch,omitempty"`
	// Cut says that Text is only the start of a longer comment. It can't be edited then, since saving what the UI has
	// would lose the rest.
	Cut bool    `json:"cut,omitempty"`
	Can doc.Can `json:"can"`
}

func pageAnnots(page *doc.Page, file *filePage) []Annot {
	geometry := page.Geometry(file.box.Crop, file.box.Rotation)
	list := page.Annots(file.annots)
	annots := make([]Annot, len(list))
	for i := range list {
		annots[i] = uiAnnot(&list[i], page.ID, geometry)
	}
	return annots
}

func uiAnnot(a *doc.Annot, pageID string, geometry doc.Geometry) Annot {
	out := Annot{
		ID: a.ID, Page: pageID, Kind: a.Kind, Rect: geometry.RectToPage(a.Rect), Color: a.Color, Width: a.Width,
		FontSize: a.FontSize, Text: doc.CleanText(a.Text), Author: cleanLine(a.Author), Created: a.Created, Modified: a.Modified,
		Parent: a.Parent, State: cleanLine(a.State), StateModel: cleanLine(a.StateModel),
		Foreign: a.Foreign(), Shape: a.Shape, Patch: a.Patch(), Can: a.Can(),
	}
	if a.Kind == doc.TextBox {
		out.Fill, out.Border, out.Padding = &a.Fill, &a.Border, &a.Padding
		out.BorderColor, out.Radius, out.Dash = &a.BorderColor, &a.Radius, a.Dash
		if len(a.Dash)%2 == 1 {
			out.Dash = slices.Concat(a.Dash, a.Dash)
		}
		turns := ((geometry.Rotation-a.Rotation)%4 + 4) % 4
		out.Turns = &turns
		extras := a.Extra()
		if a.Tip != nil {
			points := a.Tip[:]
			if extras.Knee != nil {
				points = slices.Concat(a.Tip[:], extras.Knee[:])
			}
			out.Callout = pointsToPage(points, geometry)
		}
		if a.Line != nil {
			out.Drawn = pointsToPage(a.Line, geometry)
		}
		out.Ending, out.EndingFill, out.Cloud = extras.Ending, extras.EndingFill, extras.Cloud
	}
	if len(out.Text) > maxComment {
		end := maxComment
		for !utf8.RuneStart(out.Text[end]) {
			end--
		}
		out.Text, out.Cut, out.Can.Comment = out.Text[:end], true, false
	}
	for _, quad := range a.Quads {
		out.Quads = append(out.Quads, geometry.QuadToPage(quad))
	}
	for _, stroke := range a.Strokes {
		out.Strokes = append(out.Strokes, pointsToPage(stroke, geometry))
	}
	return out
}

func pointsToPage(points []float64, geometry doc.Geometry) []float64 {
	shown := make([]float64, len(points))
	for i := 0; i+1 < len(points); i += 2 {
		shown[i], shown[i+1] = geometry.ToPage(points[i], points[i+1])
	}
	return shown
}

type Link struct {
	Rect [4]float64 `json:"rect"`
	Page string     `json:"page,omitempty"`
	Y    float64    `json:"y,omitempty"`
	URI  string     `json:"uri,omitempty"`
}

type PageInfo struct {
	Rev    int
	Links  []Link
	Annots []Annot
	Fields []Field
}

func (s *Session) PageInfo(ctx context.Context, pageID string) (PageInfo, error) {
	page, _, err := s.page(pageID)
	if err != nil {
		return PageInfo{}, err
	}
	file, err := s.filePage(ctx, engine.Interactive, page)
	if err != nil {
		return PageInfo{}, err
	}
	geometry := page.Geometry(file.box.Crop, file.box.Rotation)
	links := []Link{}
	state := s.Snapshot().State
	boxes := s.linkTargets(ctx, page.Source, file.links)
	for _, link := range file.links {
		if page.Redacted.Covers(link.Rect) {
			continue
		}
		out := Link{Rect: geometry.RectToPage(link.Rect)}
		if link.Dest.Page < 0 {
			if out.URI = safeURI(link.URI); out.URI == "" {
				continue
			}
		} else {
			target := pageOf(state, page.Source, link.Dest.Page)
			if target == nil {
				continue
			}
			out.Page = target.ID
			if link.Dest.At != nil {
				out.Y = height(target, boxes, *link.Dest.At)
			}
		}
		links = append(links, out)
	}
	return PageInfo{Rev: page.Rev, Links: links, Annots: pageAnnots(page, file), Fields: s.fields(state, page, geometry)}, nil
}

func pageOf(state *doc.State, source string, index int) *doc.Page {
	for _, page := range state.Pages {
		if page.Source == source && page.Index == index {
			return page
		}
	}
	return nil
}

// Boxes that can't be read in time are left out.
func (s *Session) linkTargets(ctx context.Context, sourceID string, links []engine.Link) map[int]engine.PageBox {
	s.mu.Lock()
	src := s.sources[sourceID]
	s.mu.Unlock()
	if src == nil || len(links) == 0 {
		return nil
	}
	known := func() map[int]engine.PageBox {
		src.mu.Lock()
		defer src.mu.Unlock()
		return maps.Clone(src.boxes)
	}
	boxes := known()
	var missing []engine.Dest
	for _, link := range links {
		if _, ok := boxes[link.Dest.Page]; !ok && link.Dest.Page >= 0 && link.Dest.At != nil {
			missing = append(missing, link.Dest)
		}
	}
	if len(missing) == 0 {
		return boxes
	}
	read := make(chan map[int]engine.PageBox, 1)
	err := s.store.Engine.With(ctx, src.file, engine.Interactive, func(d engine.Doc) error {
		read <- targetBoxes(d, missing)
		return nil
	})
	if err != nil {
		return boxes
	}
	src.mu.Lock()
	if src.boxes == nil {
		src.boxes = map[int]engine.PageBox{}
	}
	maps.Copy(src.boxes, <-read)
	src.mu.Unlock()
	return known()
}

// height is how far down the page the point is. A page without a box is taken for one that starts at 0 and isn't
// rotated, which nearly all are.
func height(page *doc.Page, boxes map[int]engine.PageBox, at [2]float64) float64 {
	box, known := boxes[page.Index]
	if !known {
		box.Crop = [4]float64{0, 0, page.Box.Width, page.Box.Height}
	}
	_, y := page.Geometry(box.Crop, box.Rotation).ToPage(at[0], at[1])
	_, bottom := page.Size()
	return min(max(y, 0), bottom)
}

func safeURI(uri string) string {
	if len(uri) > maxURI || strings.ContainsFunc(uri, unicode.IsControl) {
		return ""
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	switch parsed.Scheme {
	case "http", "https", "mailto":
		return uri
	}
	return ""
}

type OutlineItem struct {
	Title string  `json:"title"`
	Level int     `json:"level"`
	Page  *string `json:"page"`
	Y     float64 `json:"y"`
}

type outline struct {
	items []engine.OutlineItem
	boxes map[int]engine.PageBox
}

func (s *Session) outlineOf(ctx context.Context, sourceID string) (outline, error) {
	s.mu.Lock()
	src := s.sources[sourceID]
	s.mu.Unlock()
	if src == nil {
		return outline{}, noDocument(s.ID)
	}
	src.mu.Lock()
	none := src.noContents
	src.mu.Unlock()
	if none {
		return outline{}, nil
	}
	read := make(chan outline, 1)
	err := s.store.Engine.With(ctx, src.file, engine.Interactive, func(d engine.Doc) error {
		items, err := d.Outline()
		if err != nil {
			return err
		}
		dests := make([]engine.Dest, len(items))
		for i, item := range items {
			dests[i] = item.Dest
		}
		read <- outline{items, targetBoxes(d, dests)}
		return nil
	})
	if err != nil {
		return outline{}, err
	}
	found := <-read
	src.mu.Lock()
	src.noContents = len(found.items) == 0
	src.mu.Unlock()
	return found, nil
}

// Outline returns the entries that a saved file would have.
func (s *Session) Outline(ctx context.Context) ([]OutlineItem, error) {
	type place struct {
		source string
		index  int
	}
	places := map[place]int{}
	sources := []string{s.base}
	pages := s.Snapshot().State.Pages
	for at, page := range pages {
		if _, known := places[place{page.Source, page.Index}]; !known {
			places[place{page.Source, page.Index}] = at
		}
		if !slices.Contains(sources, page.Source) {
			sources = append(sources, page.Source)
		}
	}
	found := make([]outline, len(sources))
	entries := make([][]pdfwrite.Entry, len(sources))
	for i, source := range sources {
		var err error
		found[i], err = s.outlineOf(ctx, source)
		if err != nil && (i == 0 || ctx.Err() != nil) {
			return nil, err
		}
		if err != nil {
			log.Warnf("%s: contents of source %s: %v", s.ID, source, err)
		}
		entries[i] = make([]pdfwrite.Entry, len(found[i].items))
		for k, item := range found[i].items {
			at, here := places[place{source, item.Dest.Page}]
			switch {
			case item.Dest.Page < 0:
				at = pdfwrite.NoPage
			case !here:
				at = pdfwrite.Gone
			}
			entries[i][k] = pdfwrite.Entry{Level: item.Level, Page: at}
		}
	}
	lines := pdfwrite.Contents(entries[0], entries[1:]...)
	items := make([]OutlineItem, len(lines))
	for i, line := range lines {
		item := found[line.File].items[line.Index]
		items[i] = OutlineItem{Title: cleanLine(item.Title), Level: item.Level}
		if at := entries[line.File][line.Index].Page; at >= 0 {
			items[i].Page = &pages[at].ID
			if item.Dest.At != nil {
				items[i].Y = height(pages[at], found[line.File].boxes, *item.Dest.At)
			}
		}
	}
	return items, nil
}

// The outline and pages with links wait at most this long for exact places. Each needs its page parsed.
const boxBudget = 150 * time.Millisecond

func targetBoxes(d engine.Doc, dests []engine.Dest) map[int]engine.PageBox {
	boxes := map[int]engine.PageBox{}
	end := time.Now().Add(boxBudget)
	for _, dest := range dests {
		if _, known := boxes[dest.Page]; known || dest.Page < 0 || dest.At == nil {
			continue
		}
		if time.Now().After(end) {
			break
		}
		if box, err := d.Box(dest.Page); err == nil {
			boxes[dest.Page] = box
		}
	}
	return boxes
}

func (s *Session) Properties(ctx context.Context) (map[string]any, error) {
	if err := s.awaitSignatures(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	state, info, path, signed := s.history.State(), s.info, s.path, s.signed()
	s.mu.Unlock()
	size := int64(0)
	if stat, err := os.Stat(path); err == nil {
		size = stat.Size()
	}
	width, height := state.Pages[0].Size()
	return map[string]any{
		"meta": map[string]any{
			"title": state.Meta.Title, "author": state.Meta.Author,
			"subject": state.Meta.Subject, "keywords": state.Meta.Keywords,
		},
		"file": map[string]any{
			"path": pathname.Text(path), "size": size, "version": info.Version, "pages": len(state.Pages),
			"pageSize": [2]float64{width, height}, "creator": cleanLine(info.Creator), "producer": cleanLine(info.Producer),
			"created": date(info.Created), "modified": date(info.Modified),
			"encrypted": info.Encrypted, "signed": signed,
			"permissions": map[string]bool{
				"print": info.Allows(engine.MayPrint), "copy": info.Allows(engine.MayCopy),
				"change": info.Allows(engine.MayChange), "annotate": info.Allows(engine.MayAnnotate),
				"assemble": info.Allows(engine.MayAssemble),
			},
		},
	}, nil
}

func date(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func (s *Session) Document() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	answer := s.status()
	maps.Copy(answer, map[string]any{
		"canEdit": !s.info.Restricted(), "canFill": s.info.Fillable(),
		"encrypted": s.info.Encrypted, "protected": s.protected,
		"tilePx": tiles.TileSize, "pages": pageList(s.history.State()),
	})
	if s.info.Restricted() {
		answer["editBlock"] = "permissions"
	}
	if at := s.position; at != nil && at.Page < len(s.history.State().Pages) {
		position := map[string]any{"page": s.history.State().Pages[at.Page].ID, "y": at.Y, "zoom": at.Zoom}
		if at.Fit != "" {
			position["fit"] = at.Fit
		}
		answer["position"] = position
	}
	return answer
}

// Scan sends the annotations of all pages as "annots" events, and ends the document's scan before it. Requests may
// overtake each other, so one with a lower number than the running scan came late and does nothing.
func (s *Session) Scan(scanID any) error {
	// No event of the old scan may follow the answer to this request.
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return noDocument(s.ID)
	}
	if older(scanID, s.scanID) {
		return nil
	}
	if s.stopScan != nil {
		s.stopScan()
	}
	ctx, stop := context.WithCancel(s.ctx)
	s.stopScan, s.scanID = stop, scanID
	pages := s.history.State().Pages
	s.store.running.Go(func() {
		defer stop()
		s.scan(ctx, scanID, pages)
	})
	return nil
}

func older(id, than any) bool {
	a, isNumber := id.(float64)
	b, alsoNumber := than.(float64)
	return isNumber && alsoNumber && a < b
}

// No event of the scan follows once StopScan has returned. Another scan goes on: requests can overtake each other.
func (s *Session) StopScan(scanID any) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	// The ids may be lists or objects, which == can't compare.
	if s.stopScan != nil && reflect.DeepEqual(s.scanID, scanID) {
		s.stopScan()
		s.scanID = nil
	}
}

// Patches aren't counted. Pages without any annotation are left out, and those that can't be read or came in meanwhile.
func (s *Session) CountAnnots(ctx context.Context) (map[string]map[doc.Kind]int, error) {
	read := map[string]*filePage{}
	for _, page := range s.Snapshot().State.Pages {
		file, err := s.filePage(ctx, engine.Background, page)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if s.Source(s.base) == nil {
			return nil, noDocument(s.ID)
		}
		if err == nil {
			read[page.ID] = file
		}
	}
	counts := map[string]map[doc.Kind]int{}
	for _, page := range s.Snapshot().State.Pages {
		file := read[page.ID]
		if file == nil {
			continue
		}
		annots := page.Annots(file.annots)
		for i := range annots {
			if annots[i].Patch() || annots[i].IsReply() {
				continue
			}
			if counts[page.ID] == nil {
				counts[page.ID] = map[doc.Kind]int{}
			}
			counts[page.ID][annots[i].Kind]++
		}
	}
	return counts, nil
}

func (s *Session) scan(ctx context.Context, scanID any, pages []*doc.Page) {
	read := map[string]*filePage{}
	found, sent, failed := 0, time.Now(), 0
	for _, page := range pages {
		file, err := s.filePage(ctx, engine.Background, page)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if failed++; failed == 1 {
				log.Warnf("annotations of page %s: %v", page.ID, err)
			}
			continue
		}
		read[page.ID] = file
		found += len(file.annots) + len(page.Added)
		if found > 0 && (found >= scanItems || time.Since(sent) > scanInterval) {
			s.sendScanned(ctx, scanID, read, nil)
			read, found, sent = map[string]*filePage{}, 0, time.Now()
		}
	}
	if failed > 1 {
		log.Warnf("annotations of %d pages of %s can't be read", failed, s.ID)
	}
	s.sendScanned(ctx, scanID, read, &failed)
}

// The annotations are listed as they are now, which may be newer than the scan. The last event has the number of pages
// that couldn't be read.
func (s *Session) sendScanned(ctx context.Context, scanID any, read map[string]*filePage, failed *int) {
	s.changing.Lock()
	defer s.changing.Unlock()
	if ctx.Err() != nil {
		return
	}
	items := []Annot{}
	for _, page := range s.Snapshot().State.Pages {
		if file := read[page.ID]; file != nil {
			items = append(items, pageAnnots(page, file)...)
		}
	}
	event := map[string]any{"docId": s.ID, "scanId": scanID, "items": items, "done": failed != nil}
	if failed != nil {
		event["failed"] = *failed
		s.scanID = nil
	}
	s.store.Publish("annots", event)
}
