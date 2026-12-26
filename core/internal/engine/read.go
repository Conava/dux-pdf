package engine

import (
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/klippa-app/go-pdfium/enums"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/structs"
)

const (
	maxAnnots       = 5000
	maxLinks        = 5000
	maxOutline      = 10_000
	maxOutlineLevel = 32
	maxPaintObjects = 64
	maxPaintDepth   = 4
	maxReadBytes    = 32 << 20
	loopEvidence    = 64 // siblings that repeat before the outline counts as a loop
)

// A small file can list the same long text thousands of times, so the file's size is no limit.
type budget struct {
	left int
	stop func() bool
}

func newBudget(stop func() bool) *budget { return &budget{left: maxReadBytes, stop: stop} }

// take adds what every entry costs to bytes.
func (b *budget) take(bytes int) error {
	if b.stop() {
		return errTimeout
	}
	if b.left -= bytes + 64; b.left < 0 {
		return newError(CodeTooLarge, "the file lists more than %d bytes here", maxReadBytes)
	}
	return nil
}

type Permission uint32

const (
	MayPrint    Permission = 1 << 2
	MayChange   Permission = 1 << 3
	MayCopy     Permission = 1 << 4
	MayAnnotate Permission = 1 << 5
	MayAssemble Permission = 1 << 10
)

type DocInfo struct {
	Title, Author, Subject, Keywords string
	Creator, Producer                string
	Version                          string
	Created, Modified                time.Time
	Encrypted                        bool
	Permissions                      uint32 // all set for one opened with the owner password
	Signatures                       int    // see WithSignatures
	Certification                    int    // 1 to 3 when a signature limits later changes: none, forms, annotations too
	Rebuilt                          bool   // the cross-reference table was unusable, so nothing can be appended
}

func (i DocInfo) Allows(p Permission) bool { return i.Permissions&uint32(p) != 0 }

func (i DocInfo) Restricted() bool {
	return !i.Allows(MayChange) || !i.Allows(MayAnnotate) || !i.Allows(MayAssemble)
}

// Page is -1 when it leads nowhere. At is a point in PDF user space, nil for the top of the page.
type Dest struct {
	Page int
	At   *[2]float64
}

// The top level is 0.
type OutlineItem struct {
	Title string
	Level int
	Dest  Dest
}

// Rect is left, bottom, right, top in PDF user space. URI is set when Dest leads nowhere, and may hold anything.
type Link struct {
	Rect [4]float64
	Dest Dest
	URI  string
}

// RawAnnot is in PDF user space. Parent is the index on the same page of the annotation that a popup or a reply belongs
// to, -1 for none.
type RawAnnot struct {
	Index, Parent      int
	Subtype            string // "" for an entry that is no annotation, "Unknown" for one of a kind not known here
	Rect               [4]float64
	Quads              [][8]float64
	Strokes            [][]float64
	Color              string
	Width, FontSize    float64
	Fill               string
	Border, Padding    float64 // line around a text box, and how far it and the background are from Rect
	BorderColor        string  // that of the text without a line
	Radius             float64
	Upright            *int // rotation of the page at which the text of a text box is upright, nil if unknown
	Text, Author, Name string
	Created, Modified  time.Time
	Covers             bool // a closed shape that is opaque white and nothing else
	Remark             bool // there is text besides Text: with formatting, or in a popup
}

// The binding doesn't tell "there is none" from other errors. A crash inside PDFium stays one.
func (d *pdfiumDoc) lenient(err error) error {
	if err != nil && trapped(err) {
		return d.check(err)
	}
	return nil
}

func (d *pdfiumDoc) Info(stop func() bool) (DocInfo, error) {
	var info DocInfo
	var created, modified string
	for tag, into := range map[string]*string{
		"Title": &info.Title, "Author": &info.Author, "Subject": &info.Subject, "Keywords": &info.Keywords,
		"Creator": &info.Creator, "Producer": &info.Producer, "CreationDate": &created, "ModDate": &modified,
	} {
		text, err := d.in.FPDF_GetMetaText(&requests.FPDF_GetMetaText{Document: d.ref, Tag: tag})
		if err := d.lenient(err); err != nil {
			return DocInfo{}, err
		}
		if err == nil {
			*into = text.Value
		}
	}
	info.Created, info.Modified = parseDate(created), parseDate(modified)

	version, err := d.in.FPDF_GetFileVersion(&requests.FPDF_GetFileVersion{Document: d.ref})
	if err := d.lenient(err); err != nil {
		return DocInfo{}, err
	}
	if err == nil {
		info.Version = fmt.Sprintf("%d.%d", version.FileVersion/10, version.FileVersion%10)
	}
	security, err := d.in.FPDF_GetSecurityHandlerRevision(&requests.FPDF_GetSecurityHandlerRevision{Document: d.ref})
	if err != nil {
		return DocInfo{}, d.check(err)
	}
	info.Encrypted = security.SecurityHandlerRevision >= 0
	permissions, err := d.in.FPDF_GetDocPermissions(&requests.FPDF_GetDocPermissions{Document: d.ref})
	if err != nil {
		return DocInfo{}, d.check(err)
	}
	info.Permissions = permissions.DocPermissions
	table, err := d.in.FPDF_DocumentHasValidCrossReferenceTable(&requests.FPDF_DocumentHasValidCrossReferenceTable{Document: d.ref})
	if err != nil {
		return DocInfo{}, d.check(err)
	}
	info.Rebuilt = !table.DocumentHasValidCrossReferenceTable
	info.Signatures, info.Certification, err = d.signatures(stop)
	return info, err
}

func (d *pdfiumDoc) signatures(stop func() bool) (count, certification int, err error) {
	fields, err := d.in.FPDF_GetSignatureCount(&requests.FPDF_GetSignatureCount{Document: d.ref})
	if err != nil {
		return 0, 0, d.check(err)
	}
	gaps := gapReader{src: d.src, left: maxGapBytes}
	for i := range fields.Count {
		if stop() {
			return 0, 0, errTimeout
		}
		field, err := d.in.FPDF_GetSignatureObject(&requests.FPDF_GetSignatureObject{Document: d.ref, Index: i})
		if err != nil {
			return 0, 0, d.check(err)
		}
		// PDFium also counts fields nobody has signed yet.
		signed, err := d.in.FPDFSignatureObj_GetContents(&requests.FPDFSignatureObj_GetContents{Signature: field.Signature})
		if err != nil {
			return 0, 0, d.check(err)
		}
		if len(signed.Contents) == 0 {
			continue
		}
		covered, err := d.in.FPDFSignatureObj_GetByteRange(&requests.FPDFSignatureObj_GetByteRange{Signature: field.Signature})
		if err != nil {
			return 0, 0, d.check(err)
		}
		broken, err := gaps.misfit(covered.ByteRange)
		if err != nil {
			return 0, 0, err
		}
		if broken {
			continue
		}
		count++
		limit, err := d.in.FPDFSignatureObj_GetDocMDPPermission(&requests.FPDFSignatureObj_GetDocMDPPermission{Signature: field.Signature})
		if err := d.lenient(err); err != nil {
			return 0, 0, err
		}
		if err == nil {
			certification = stricter(certification, limit.DocMDPPermission)
		}
	}
	return count, certification, nil
}

type bookmark struct {
	ref references.FPDF_BOOKMARK
	OutlineItem
}

func (d *pdfiumDoc) Outline(stop func() bool) ([]OutlineItem, error) {
	r := outlineReader{doc: d, budget: newBudget(stop)}
	err := r.below(nil, 0)
	return r.items, err
}

type outlineReader struct {
	doc    *pdfiumDoc
	budget *budget
	read   int
	items  []OutlineItem
}

func (r *outlineReader) below(parent *references.FPDF_BOOKMARK, level int) error {
	if level >= maxOutlineLevel {
		return nil
	}
	siblings, err := r.siblings(parent, level)
	if err != nil {
		return err
	}
	for _, entry := range siblings {
		if len(r.items) >= maxOutline {
			return nil
		}
		r.items = append(r.items, entry.OutlineItem)
		if err := r.below(&entry.ref, level+1); err != nil {
			return err
		}
	}
	return nil
}

func (r *outlineReader) siblings(parent *references.FPDF_BOOKMARK, level int) ([]bookmark, error) {
	d := r.doc
	first, err := d.in.FPDFBookmark_GetFirstChild(&requests.FPDFBookmark_GetFirstChild{Document: d.ref, Bookmark: parent})
	if err != nil {
		return nil, d.check(err)
	}
	var list []bookmark
	loop := loopFinder{seed: maphash.MakeSeed()}
	for next := first.Bookmark; next != nil && r.read < maxOutline; r.read++ {
		title, err := d.in.FPDFBookmark_GetTitle(&requests.FPDFBookmark_GetTitle{Bookmark: *next})
		if err := d.lenient(err); err != nil {
			return nil, err
		}
		entry := bookmark{ref: *next, OutlineItem: OutlineItem{Level: level}}
		if err == nil {
			entry.Title = title.Title
		}
		if err := r.budget.take(len(entry.Title)); err != nil {
			return nil, err
		}
		if entry.Dest, err = d.bookmarkDest(*next); err != nil {
			return nil, err
		}
		list = append(list, entry)
		if extra := loop.add(entry.OutlineItem); extra > 0 {
			return list[:len(list)-extra], nil
		}
		following, err := d.in.FPDFBookmark_GetNextSibling(&requests.FPDFBookmark_GetNextSibling{Document: d.ref, Bookmark: *next})
		if err != nil {
			return nil, d.check(err)
		}
		next = following.Bookmark
	}
	return list, nil
}

// loopFinder notices when a list of siblings leads back into itself. The binding gives the same bookmark a
// new handle each time, so a loop only shows in its content: at least one whole round and loopEvidence
// entries equal those before them. The distance to compare at comes from Brent's cycle detection.
type loopFinder struct {
	seed           maphash.Seed
	keys           []uint64
	mark           int // the entry the following ones are compared with
	distance, turn int // from mark, and the distance at which mark moves on
}

// add returns how many entries at the end repeat earlier ones.
func (l *loopFinder) add(item OutlineItem) int {
	var h maphash.Hash
	h.SetSeed(l.seed)
	maphash.WriteComparable(&h, item.Title)
	maphash.WriteComparable(&h, item.Dest.Page)
	if item.Dest.At != nil {
		maphash.WriteComparable(&h, *item.Dest.At)
	}
	last := len(l.keys)
	l.keys = append(l.keys, h.Sum64())
	if last == 0 {
		l.turn = 1
		return 0
	}
	l.distance++
	// PDFium itself stops at an entry that follows itself, so equal ones in a row are different entries.
	if l.distance > 1 && l.keys[last] == l.keys[l.mark] {
		run := 0
		for i := last; i >= l.distance && l.keys[i] == l.keys[i-l.distance]; i-- {
			run++
		}
		if run >= max(l.distance, loopEvidence) {
			return run
		}
	}
	if l.distance == l.turn {
		l.mark, l.distance, l.turn = last, 0, 2*l.turn
	}
	return 0
}

func (d *pdfiumDoc) bookmarkDest(ref references.FPDF_BOOKMARK) (Dest, error) {
	action, err := d.in.FPDFBookmark_GetAction(&requests.FPDFBookmark_GetAction{Bookmark: ref})
	if err != nil {
		return Dest{}, d.check(err)
	}
	if action.Action != nil {
		dest, _, err := d.action(*action.Action)
		return dest, err
	}
	dest, err := d.in.FPDFBookmark_GetDest(&requests.FPDFBookmark_GetDest{Document: d.ref, Bookmark: ref})
	if err != nil {
		return Dest{}, d.check(err)
	}
	return d.dest(dest.Dest)
}

// Only a jump in this document and an address count: PDFium would take the page of another file for one of this.
func (d *pdfiumDoc) action(ref references.FPDF_ACTION) (Dest, string, error) {
	nowhere := Dest{Page: -1}
	kind, err := d.in.FPDFAction_GetType(&requests.FPDFAction_GetType{Action: ref})
	if err != nil {
		return nowhere, "", d.check(err)
	}
	switch kind.Type {
	case enums.FPDF_ACTION_ACTION_GOTO:
		dest, err := d.in.FPDFAction_GetDest(&requests.FPDFAction_GetDest{Document: d.ref, Action: ref})
		if err != nil {
			return nowhere, "", d.check(err)
		}
		target, err := d.dest(dest.Dest)
		return target, "", err
	case enums.FPDF_ACTION_ACTION_URI:
		uri, err := d.in.FPDFAction_GetURIPath(&requests.FPDFAction_GetURIPath{Document: d.ref, Action: ref})
		if err != nil || uri.URIPath == nil {
			return nowhere, "", d.lenient(err)
		}
		return nowhere, *uri.URIPath, nil
	}
	return nowhere, "", nil
}

func (d *pdfiumDoc) dest(ref *references.FPDF_DEST) (Dest, error) {
	nowhere := Dest{Page: -1}
	if ref == nil {
		return nowhere, nil
	}
	page, err := d.in.FPDFDest_GetDestPageIndex(&requests.FPDFDest_GetDestPageIndex{Document: d.ref, Dest: *ref})
	if err != nil || page.Index < 0 {
		return nowhere, d.lenient(err)
	}
	dest := Dest{Page: page.Index}
	view, err := d.in.FPDFDest_GetView(&requests.FPDFDest_GetView{Dest: *ref})
	if err != nil {
		return dest, d.lenient(err)
	}
	switch p := view.Params; {
	case view.DestView == enums.FPDF_PDFDEST_VIEW_XYZ:
		at, err := d.in.FPDFDest_GetLocationInPage(&requests.FPDFDest_GetLocationInPage{Dest: *ref})
		if err != nil {
			return dest, d.lenient(err)
		}
		if at.Y != nil {
			dest.At = &[2]float64{0, finite(*at.Y)}
			if at.X != nil {
				dest.At[0] = finite(*at.X)
			}
		}
	case (view.DestView == enums.FPDF_PDFDEST_VIEW_FITH || view.DestView == enums.FPDF_PDFDEST_VIEW_FITBH) && len(p) > 0:
		dest.At = &[2]float64{0, finite(p[0])}
	case view.DestView == enums.FPDF_PDFDEST_VIEW_FITR && len(p) == 4:
		dest.At = &[2]float64{finite(p[0]), finite(p[3])}
	}
	return dest, nil
}

func (d *pdfiumDoc) Links(index int, stop func() bool) ([]Link, error) {
	page, err := d.page(index)
	if err != nil {
		return nil, err
	}
	var links []Link
	budget := newBudget(stop)
	for position := 0; len(links) < maxLinks; {
		found, err := d.in.FPDFLink_Enumerate(&requests.FPDFLink_Enumerate{Page: page, StartPos: position})
		if err != nil {
			return nil, d.check(err)
		}
		if found.Link == nil || found.NextStartPos == nil {
			break
		}
		position = *found.NextStartPos
		link, err := d.link(*found.Link)
		if err != nil {
			return nil, err
		}
		if err := budget.take(len(link.URI)); err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, nil
}

func (d *pdfiumDoc) link(ref references.FPDF_LINK) (Link, error) {
	link := Link{Dest: Dest{Page: -1}}
	area, err := d.in.FPDFLink_GetAnnotRect(&requests.FPDFLink_GetAnnotRect{Link: ref})
	if err := d.lenient(err); err != nil {
		return link, err
	}
	if err == nil && area.Rect != nil {
		link.Rect = rect(*area.Rect)
	}
	action, err := d.in.FPDFLink_GetAction(&requests.FPDFLink_GetAction{Link: ref})
	if err != nil {
		return link, d.check(err)
	}
	if action.Action != nil {
		link.Dest, link.URI, err = d.action(*action.Action)
		return link, err
	}
	dest, err := d.in.FPDFLink_GetDest(&requests.FPDFLink_GetDest{Document: d.ref, Link: ref})
	if err != nil {
		return link, d.check(err)
	}
	link.Dest, err = d.dest(dest.Dest)
	return link, err
}

var subtypes = map[enums.FPDF_ANNOTATION_SUBTYPE]string{
	enums.FPDF_ANNOT_SUBTYPE_TEXT: "Text", enums.FPDF_ANNOT_SUBTYPE_LINK: "Link",
	enums.FPDF_ANNOT_SUBTYPE_FREETEXT: "FreeText", enums.FPDF_ANNOT_SUBTYPE_LINE: "Line",
	enums.FPDF_ANNOT_SUBTYPE_SQUARE: "Square", enums.FPDF_ANNOT_SUBTYPE_CIRCLE: "Circle",
	enums.FPDF_ANNOT_SUBTYPE_POLYGON: "Polygon", enums.FPDF_ANNOT_SUBTYPE_POLYLINE: "PolyLine",
	enums.FPDF_ANNOT_SUBTYPE_HIGHLIGHT: "Highlight", enums.FPDF_ANNOT_SUBTYPE_UNDERLINE: "Underline",
	enums.FPDF_ANNOT_SUBTYPE_SQUIGGLY: "Squiggly", enums.FPDF_ANNOT_SUBTYPE_STRIKEOUT: "StrikeOut",
	enums.FPDF_ANNOT_SUBTYPE_STAMP: "Stamp", enums.FPDF_ANNOT_SUBTYPE_CARET: "Caret",
	enums.FPDF_ANNOT_SUBTYPE_INK: "Ink", enums.FPDF_ANNOT_SUBTYPE_POPUP: "Popup",
	enums.FPDF_ANNOT_SUBTYPE_WIDGET: "Widget", enums.FPDF_ANNOT_SUBTYPE_FILEATTACHMENT: "FileAttachment",
	enums.FPDF_ANNOT_SUBTYPE_REDACT: "Redact",
}

func (d *pdfiumDoc) Annots(index int, stop func() bool) ([]RawAnnot, error) {
	page, err := d.page(index)
	if err != nil {
		return nil, err
	}
	count, err := d.in.FPDFPage_GetAnnotCount(&requests.FPDFPage_GetAnnotCount{Page: page})
	if err != nil {
		return nil, d.check(err)
	}
	if count.Count == 0 {
		return nil, nil
	}
	if d.drawn[index] {
		// Drawing makes an appearance for annotations without one, and PDFium then hides their color.
		fresh, err := d.open(d.src)
		if err != nil {
			return nil, err
		}
		defer fresh.close()
		return fresh.Annots(index, stop)
	}
	annots := make([]RawAnnot, min(count.Count, maxAnnots))
	for i := range annots {
		annots[i] = RawAnnot{Index: i, Parent: -1}
	}
	budget := newBudget(stop)
	var bare []int // drawings without an appearance
	for i := range annots {
		if err := budget.take(0); err != nil {
			return nil, err
		}
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: page, Index: i})
		if err := d.lenient(err); err != nil {
			return nil, err
		}
		if err != nil {
			continue // an entry that is no annotation still counts in the numbering
		}
		reader := annotReader{doc: d, page: page, ref: opened.Annotation, budget: budget}
		reader.read(annots, i)
		_, err = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: opened.Annotation})
		if reader.err == nil {
			reader.err = d.lenient(err)
		}
		if reader.err != nil {
			return nil, reader.err
		}
		if reader.bare {
			bare = append(bare, i)
		}
	}
	return annots, d.lineWidths(index, annots, bare, stop)
}

// PDFium tells no width from a border style, but uses it for the appearance it makes when it draws the page. That hides
// colors, so it comes last.
func (d *pdfiumDoc) lineWidths(index int, annots []RawAnnot, drawings []int, stop func() bool) error {
	if len(drawings) == 0 {
		return nil
	}
	start := time.Now()
	_, _, err := d.draw(RenderRequest{Page: index, W: 1, H: 1, Width: 1, Height: 1}, func() bool {
		return stop() || time.Since(start) > widthLimit
	})
	if errors.Is(err, errTimeout) {
		return nil // the widths stay unknown
	}
	if err != nil {
		return err
	}
	page, err := d.page(index)
	if err != nil {
		return err
	}
	for _, i := range drawings {
		opened, err := d.in.FPDFPage_GetAnnot(&requests.FPDFPage_GetAnnot{Page: page, Index: i})
		if err != nil {
			return d.check(err)
		}
		reader := annotReader{doc: d, page: page, ref: opened.Annotation}
		if width := reader.drawnWith(paint{}).width; width > 0 {
			annots[i].Width = width
		}
		_, err = d.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: opened.Annotation})
		if reader.ok(err); reader.err != nil {
			return reader.err
		}
	}
	return nil
}

// err is set once PDFium crashed or the budget is used up; what is merely missing stays empty.
type annotReader struct {
	doc    *pdfiumDoc
	page   requests.Page
	ref    references.FPDF_ANNOTATION
	budget *budget
	bare   bool
	err    error
}

func (r *annotReader) take(bytes int) bool {
	if r.err == nil {
		r.err = r.budget.take(bytes)
	}
	return r.err == nil
}

func (r *annotReader) read(annots []RawAnnot, index int) {
	a := &annots[index]
	in := r.doc.in
	// Something else than an annotation may be listed. It keeps an empty subtype.
	typed, err := in.FPDFAnnot_HasKey(&requests.FPDFAnnot_HasKey{Annotation: r.ref, Key: "Subtype"})
	if !r.ok(err) || !typed.HasKey {
		return
	}
	a.Subtype = "Unknown"
	if kind, err := in.FPDFAnnot_GetSubtype(&requests.FPDFAnnot_GetSubtype{Annotation: r.ref}); r.ok(err) && subtypes[kind.Subtype] != "" {
		a.Subtype = subtypes[kind.Subtype]
	}
	if area, err := in.FPDFAnnot_GetRect(&requests.FPDFAnnot_GetRect{Annotation: r.ref}); r.ok(err) {
		a.Rect = rect(area.Rect)
	}
	switch a.Subtype {
	case "Popup":
		if parent := r.linked("Parent"); parent >= 0 {
			a.Parent = parent
		}
		a.Remark = r.has("RC") || strings.TrimSpace(r.text("Contents")) != ""
		return
	case "Link", "Widget":
		return
	}
	a.Text, a.Author, a.Name = r.text("Contents"), r.text("T"), r.text("NM")
	a.Created, a.Modified = parseDate(r.text("CreationDate")), parseDate(r.text("M"))
	a.Remark = r.has("RC")
	a.Parent = r.linked("IRT")
	if popup := r.linked("Popup"); popup >= 0 && popup < len(annots) {
		annots[popup].Parent = index
	}
	switch a.Subtype {
	case "Highlight", "Underline", "StrikeOut":
		a.Quads = r.quads(a.Rect)
	case "Ink":
		a.Strokes = r.strokes()
	}
	r.look(a)
	if a.Subtype == "FreeText" {
		r.frame(a)
	}
}

// InsetsKey repeats the /RD of our text boxes, since PDFium can only read strings: how far the box lies inside of the
// area the drawing takes, as "left top right bottom".
const InsetsKey = "DuxPDFInsets"

// BorderColorKey keeps the color of a text box's border while none is drawn.
const BorderColorKey = "DuxPDFBorderColor"

// UprightKey has the rotation of the page at which the text is upright, in quarter turns from 0 to 3. The page may be
// turned further, and its text with it.
const UprightKey = "DuxPDFUpright"

func ParseUpright(text string) (turns int, ok bool) {
	turns, err := strconv.Atoi(text)
	return turns, err == nil && turns >= 0 && turns < 4
}

const (
	textBoxPadding = 4.0
	minPadding     = 0.5
	longestSide    = 14400.0
)

// PDFium hides the entries for background and border, so what counts is what the drawing has as large as the box. Rect
// becomes the area of the text.
func (r *annotReader) frame(a *RawAnnot) {
	insets, own := parseInsets(a.Rect, r.text(InsetsKey))
	a.Padding = textBoxPadding
	a.BorderColor = a.Color
	if color := strings.ToLower(r.text(BorderColorKey)); isColor(color) {
		a.BorderColor = color
	}
	if turns, ok := ParseUpright(r.text(UprightKey)); ok {
		a.Upright = &turns
	}
	// The background and border drawn by this app are away from the text on every side. Without them only
	// letters stick out.
	if closest := slices.Min(insets[:]); !own || closest > 0 {
		r.panel(a, own)
		framed := a.Fill != "" || a.Border > 0
		if framed && own {
			a.Padding = math.Round(max(closest-a.Border/2, 0)*1000) / 1000
		} else if framed {
			// Boxes of other apps can be tight. A line of text is about 1.4 times as high as its size.
			lines := strings.Count(a.Text, "\n") + strings.Count(a.Text, "\r") + 1
			room := min(a.Rect[2]-a.Rect[0], a.Rect[3]-a.Rect[1])
			a.Padding = min(max((room-a.Border-1.4*a.FontSize*float64(lines))/2, minPadding), textBoxPadding)
			for i := range insets {
				insets[i] = a.Padding + a.Border/2
			}
		}
	} else {
		a.Radius, _ = r.border()
	}
	a.Rect = inner(a.Rect, insets)
}

func (r *annotReader) panel(a *RawAnnot, own bool) {
	radius, width := r.border()
	side := min(a.Rect[2]-a.Rect[0], a.Rect[3]-a.Rect[1])
	_, err := r.doc.in.FPDFAnnot_GetColor(&requests.FPDFAnnot_GetColor{Annotation: r.ref, ColorType: enums.FPDFANNOT_COLORTYPE_Color})
	if r.ok(err) {
		// Nothing is drawn yet, and the entries are there to read.
		a.Radius, a.Border = min(radius, side/2), min(width, side)
		a.Fill = r.color("C", enums.FPDFANNOT_COLORTYPE_Color)
		return
	}
	p := r.drawnWith(paint{around: &[2]float64{a.Rect[2] - a.Rect[0], a.Rect[3] - a.Rect[1]}})
	scale := 1.0
	// PDFium doesn't tell the /BBox that viewers fit into Rect. A frame larger than Rect only shows because it
	// is made smaller by that. One that is a little larger has its line on the edge.
	if p.frame.side > 1.05*side {
		scale = side / (p.frame.side + p.width)
	}
	a.Fill, a.Border = p.fill, math.Round(min(p.width*scale, side)*1000)/1000
	drawn := p.frame.radius * scale
	a.Radius = math.Round(min(drawn, side/2)*1000) / 1000
	if p.stroke != "" {
		a.BorderColor = p.stroke
	}
	// Corners are drawn only as round as the box has room for, and not at all without background and border.
	bare := p.fill == "" && p.stroke == ""
	if own && (bare || drawn > 0 && math.Abs(min(radius, p.frame.side/2*scale)-drawn) < 0.01) {
		a.Radius = radius
	}
}

// PDFium says black when there is none.
func (r *annotReader) color(key string, kind enums.FPDFANNOT_COLORTYPE) string {
	if !r.has(key) {
		return ""
	}
	color, err := r.doc.in.FPDFAnnot_GetColor(&requests.FPDFAnnot_GetColor{Annotation: r.ref, ColorType: kind})
	if !r.ok(err) {
		return ""
	}
	return hex(structs.FPDF_COLOR{R: color.R, G: color.G, B: color.B})
}

// PDFium doesn't hide the /Border entry.
func (r *annotReader) border() (radius, width float64) {
	entry, err := r.doc.in.FPDFAnnot_GetBorder(&requests.FPDFAnnot_GetBorder{Annotation: r.ref})
	if !r.ok(err) {
		return 0, 0
	}
	radius = min(max(finite(entry.HorizontalRadius), 0), max(finite(entry.VerticalRadius), 0))
	if radius > longestSide {
		radius = 0
	}
	return math.Round(radius*1000) / 1000, max(finite(entry.BorderWidth), 0)
}

func isColor(text string) bool {
	if len(text) != 7 || text[0] != '#' {
		return false
	}
	_, err := strconv.ParseUint(text[1:], 16, 32)
	return err == nil
}

func parseInsets(area [4]float64, text string) (insets [4]float64, ok bool) {
	fields := strings.Fields(text)
	if len(fields) != 4 {
		return insets, false
	}
	for i, field := range fields {
		value, err := strconv.ParseFloat(field, 64)
		if err != nil || !(value >= 0) || math.IsInf(value, 0) {
			return [4]float64{}, false
		}
		insets[i] = value
	}
	if inner(area, insets) == area && insets != [4]float64{} {
		return [4]float64{}, false
	}
	return insets, true
}

func inner(area, insets [4]float64) [4]float64 {
	box := [4]float64{area[0] + insets[0], area[1] + insets[3], area[2] - insets[2], area[3] - insets[1]}
	if box[0] >= box[2] || box[1] >= box[3] {
		return area
	}
	return box
}

func (r *annotReader) ok(err error) bool {
	if r.err == nil {
		r.err = r.doc.lenient(err)
	}
	return err == nil
}

func (r *annotReader) has(key string) bool {
	entry, err := r.doc.in.FPDFAnnot_HasKey(&requests.FPDFAnnot_HasKey{Annotation: r.ref, Key: key})
	return r.ok(err) && entry.HasKey
}

func (r *annotReader) text(key string) string {
	if r.err != nil {
		return ""
	}
	value, err := r.doc.in.FPDFAnnot_GetStringValue(&requests.FPDFAnnot_GetStringValue{Annotation: r.ref, Key: key})
	if !r.ok(err) || !r.take(len(value.Value)) {
		return ""
	}
	return value.Value
}

func (r *annotReader) linked(key string) int {
	other, err := r.doc.in.FPDFAnnot_GetLinkedAnnot(&requests.FPDFAnnot_GetLinkedAnnot{Annotation: r.ref, Key: key})
	if !r.ok(err) {
		return -1
	}
	at, err := r.doc.in.FPDFPage_GetAnnotIndex(&requests.FPDFPage_GetAnnotIndex{Page: r.page, Annotation: other.LinkedAnnotation})
	found := r.ok(err)
	_, err = r.doc.in.FPDFPage_CloseAnnot(&requests.FPDFPage_CloseAnnot{Annotation: other.LinkedAnnotation})
	r.ok(err)
	if !found {
		return -1
	}
	return at.Index
}

func (r *annotReader) quads(area [4]float64) [][8]float64 {
	whole := [][8]float64{{area[0], area[3], area[2], area[3], area[0], area[1], area[2], area[1]}}
	count, err := r.doc.in.FPDFAnnot_CountAttachmentPoints(&requests.FPDFAnnot_CountAttachmentPoints{Annotation: r.ref})
	if !r.ok(err) {
		return whole
	}
	var quads [][8]float64
	for i := range count.Count {
		if !r.take(0) {
			break
		}
		points, err := r.doc.in.FPDFAnnot_GetAttachmentPoints(&requests.FPDFAnnot_GetAttachmentPoints{Annotation: r.ref, Index: i})
		if r.ok(err) {
			quads = append(quads, quad(points.QuadPoints))
		}
	}
	if len(quads) == 0 {
		return whole
	}
	return quads
}

// Most apps write top left, top right, bottom left, bottom right. Some follow the specification, which goes around from
// the bottom left.
func quad(p structs.FPDF_FS_QUADPOINTSF) [8]float64 {
	x1, y1, x2, y2 := finite(p.X1), finite(p.Y1), finite(p.X2), finite(p.Y2)
	x3, y3, x4, y4 := finite(p.X3), finite(p.Y3), finite(p.X4), finite(p.Y4)
	if (x2-x1)*(x4-x3)+(y2-y1)*(y4-y3) < 0 {
		return [8]float64{x4, y4, x3, y3, x1, y1, x2, y2}
	}
	return [8]float64{x1, y1, x2, y2, x3, y3, x4, y4}
}

func (r *annotReader) strokes() [][]float64 {
	count, err := r.doc.in.FPDFAnnot_GetInkListCount(&requests.FPDFAnnot_GetInkListCount{Annotation: r.ref})
	if !r.ok(err) {
		return nil
	}
	var strokes [][]float64
	for i := range count.Count {
		if !r.take(0) {
			break
		}
		path, err := r.doc.in.FPDFAnnot_GetInkListPath(&requests.FPDFAnnot_GetInkListPath{Annotation: r.ref, Index: i})
		if !r.ok(err) || len(path.Path) == 0 || !r.take(16*len(path.Path)) {
			continue
		}
		stroke := make([]float64, 0, 2*len(path.Path))
		for _, point := range path.Path {
			stroke = append(stroke, finite(point.X), finite(point.Y))
		}
		strokes = append(strokes, stroke)
	}
	return strokes
}

func (r *annotReader) look(a *RawAnnot) {
	if a.Subtype == "FreeText" {
		a.Color, a.FontSize = parseDefaultAppearance(r.text("DA"))
		return
	}
	closed := a.Subtype == "Square" || a.Subtype == "Circle" || a.Subtype == "Polygon"
	if border, err := r.doc.in.FPDFAnnot_GetBorder(&requests.FPDFAnnot_GetBorder{Annotation: r.ref}); r.ok(err) && a.Subtype == "Ink" {
		a.Width = finite(border.BorderWidth)
	}
	color, err := r.doc.in.FPDFAnnot_GetColor(&requests.FPDFAnnot_GetColor{Annotation: r.ref, ColorType: enums.FPDFANNOT_COLORTYPE_Color})
	if r.ok(err) {
		a.Color = hex(structs.FPDF_COLOR{R: color.R, G: color.G, B: color.B})
		r.bare = a.Subtype == "Ink"
		a.Covers = closed && color.A == 255 && a.Color == white && r.color("IC", enums.FPDFANNOT_COLORTYPE_InteriorColor) == white
		return
	}
	// PDFium refuses the color entry of an annotation that has an appearance, so the color it is drawn in
	// counts.
	p := r.drawnWith(paint{})
	if p.width > 0 && a.Subtype == "Ink" {
		a.Width = min(p.width, longestSide)
	}
	a.Covers = closed && r.covers()
	first, second := p.stroke, p.fill
	if a.Subtype == "Highlight" || a.Subtype == "Text" {
		first, second = second, first
	}
	switch {
	case first != "":
		a.Color = first
	case second != "":
		a.Color = second
	case a.Subtype == "Highlight" || a.Subtype == "Text":
		a.Color = "#ffff00"
	default:
		a.Color = "#000000"
	}
}

const white = "#ffffff"

// An appearance with too much in it to look at everything doesn't count.
func (r *annotReader) covers() bool {
	left, area := maxPaintObjects, false
	objects, err := r.doc.in.FPDFAnnot_GetObjectCount(&requests.FPDFAnnot_GetObjectCount{Annotation: r.ref})
	if !r.ok(err) {
		return false
	}
	for i := range objects.Count {
		object, err := r.doc.in.FPDFAnnot_GetObject(&requests.FPDFAnnot_GetObject{Annotation: r.ref, Index: i})
		if !r.ok(err) || !r.allWhite(object.PageObject, maxPaintDepth, &left, &area) {
			return false
		}
	}
	return area
}

// allWhite sets area when there is one in object.
func (r *annotReader) allWhite(object references.FPDF_PAGEOBJECT, depth int, left *int, area *bool) bool {
	*left--
	if depth == 0 || *left < 0 {
		return false
	}
	in := r.doc.in
	blended, err := in.FPDFPageObj_HasTransparency(&requests.FPDFPageObj_HasTransparency{PageObject: object})
	if !r.ok(err) || blended.HasTransparency {
		return false
	}
	kind, err := in.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object})
	if !r.ok(err) {
		return false
	}
	switch kind.Type {
	case enums.FPDF_PAGEOBJ_FORM:
		inner, err := in.FPDFFormObj_CountObjects(&requests.FPDFFormObj_CountObjects{PageObject: object})
		if !r.ok(err) {
			return false
		}
		for i := range inner.Count {
			child, err := in.FPDFFormObj_GetObject(&requests.FPDFFormObj_GetObject{PageObject: object, Index: uint64(i)})
			if !r.ok(err) || !r.allWhite(child.PageObject, depth-1, left, area) {
				return false
			}
		}
		return true
	case enums.FPDF_PAGEOBJ_PATH:
		mode, err := in.FPDFPath_GetDrawMode(&requests.FPDFPath_GetDrawMode{PageObject: object})
		if !r.ok(err) {
			return false
		}
		if mode.Stroke {
			line, err := in.FPDFPageObj_GetStrokeColor(&requests.FPDFPageObj_GetStrokeColor{PageObject: object})
			if !r.ok(err) || hex(line.StrokeColor) != white {
				return false
			}
		}
		if mode.FillMode != enums.FPDF_FILLMODE_NONE {
			fill, err := in.FPDFPageObj_GetFillColor(&requests.FPDFPageObj_GetFillColor{PageObject: object})
			if !r.ok(err) || hex(fill.FillColor) != white {
				return false
			}
			*area = true
		}
		return true
	}
	return false
}

type paint struct {
	fill, stroke string
	width        float64
	around       *[2]float64 // look only at paths that are about this wide and high
	frame        outline     // of the line around, or else of the area
}

// side is the shorter one, without the line.
type outline struct{ side, radius float64 }

func (r *annotReader) drawnWith(p paint) paint {
	left := maxPaintObjects
	objects, err := r.doc.in.FPDFAnnot_GetObjectCount(&requests.FPDFAnnot_GetObjectCount{Annotation: r.ref})
	if !r.ok(err) {
		return p
	}
	for i := range objects.Count {
		object, err := r.doc.in.FPDFAnnot_GetObject(&requests.FPDFAnnot_GetObject{Annotation: r.ref, Index: i})
		if left <= 0 || !r.ok(err) {
			break
		}
		r.paint(object.PageObject, &p, maxPaintDepth, &left)
	}
	return p
}

func (r *annotReader) paint(object references.FPDF_PAGEOBJECT, p *paint, depth int, left *int) {
	*left--
	if depth == 0 || *left < 0 {
		return
	}
	in := r.doc.in
	kind, err := in.FPDFPageObj_GetType(&requests.FPDFPageObj_GetType{PageObject: object})
	if !r.ok(err) {
		return
	}
	filled, stroked := false, false
	switch kind.Type {
	case enums.FPDF_PAGEOBJ_FORM:
		inner, err := in.FPDFFormObj_CountObjects(&requests.FPDFFormObj_CountObjects{PageObject: object})
		if !r.ok(err) {
			return
		}
		for i := range inner.Count {
			child, err := in.FPDFFormObj_GetObject(&requests.FPDFFormObj_GetObject{PageObject: object, Index: uint64(i)})
			if *left <= 0 || !r.ok(err) {
				return
			}
			r.paint(child.PageObject, p, depth-1, left)
		}
	case enums.FPDF_PAGEOBJ_TEXT:
		filled = p.around == nil
	case enums.FPDF_PAGEOBJ_PATH:
		if p.around != nil && !r.about(object, *p.around) {
			return
		}
		mode, err := in.FPDFPath_GetDrawMode(&requests.FPDFPath_GetDrawMode{PageObject: object})
		if r.ok(err) {
			filled, stroked = mode.FillMode != enums.FPDF_FILLMODE_NONE, mode.Stroke
		}
	}
	if filled && p.fill == "" {
		if color, err := in.FPDFPageObj_GetFillColor(&requests.FPDFPageObj_GetFillColor{PageObject: object}); r.ok(err) {
			p.fill = hex(color.FillColor)
		}
		if p.around != nil && !stroked && p.stroke == "" {
			p.frame = r.outline(object, 0)
		}
	}
	if stroked && p.stroke == "" {
		if color, err := in.FPDFPageObj_GetStrokeColor(&requests.FPDFPageObj_GetStrokeColor{PageObject: object}); r.ok(err) {
			p.stroke = hex(color.StrokeColor)
		}
		if width, err := in.FPDFPageObj_GetStrokeWidth(&requests.FPDFPageObj_GetStrokeWidth{PageObject: object}); r.ok(err) {
			m := r.matrix(object)
			p.width = finite(width.StrokeWidth) * math.Sqrt(math.Abs(m[0]*m[3]-m[1]*m[2]))
		}
		if p.around != nil {
			p.frame = r.outline(object, p.width)
		}
	}
}

// The box may be turned, and the line of a border may lie inside.
func (r *annotReader) about(object references.FPDF_PAGEOBJECT, size [2]float64) bool {
	const most = 0.75
	b, err := r.doc.in.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: object})
	if !r.ok(err) {
		return false
	}
	w, h := finite(b.Right)-finite(b.Left), finite(b.Top)-finite(b.Bottom)
	return w >= most*size[0] && h >= most*size[1] || h >= most*size[0] && w >= most*size[1]
}

// matrix leads from the numbers of a path to the units of the appearance.
func (r *annotReader) matrix(object references.FPDF_PAGEOBJECT) [6]float64 {
	got, err := r.doc.in.FPDFPageObj_GetMatrix(&requests.FPDFPageObj_GetMatrix{PageObject: object})
	if !r.ok(err) {
		return [6]float64{1, 0, 0, 1, 0, 0}
	}
	m := got.Matrix
	return [6]float64{finite(m.A), finite(m.B), finite(m.C), finite(m.D), finite(m.E), finite(m.F)}
}

// outline has a radius only for a rectangle with four equally round corners, each a single curve.
func (r *annotReader) outline(path references.FPDF_PAGEOBJECT, line float64) outline {
	const (
		perCurve    = 3  // control points and the end, each listed as a segment
		maxSegments = 20 // start, four lines, four curves, and room for what closes it
	)
	in := r.doc.in
	count, err := in.FPDFPath_CountSegments(&requests.FPDFPath_CountSegments{PageObject: path})
	if !r.ok(err) {
		return outline{}
	}
	if count.Count > maxSegments {
		b, err := in.FPDFPageObj_GetBounds(&requests.FPDFPageObj_GetBounds{PageObject: path})
		if !r.ok(err) {
			return outline{}
		}
		// PDFium adds the whole line on every side, not half of it.
		return outline{side: min(finite(b.Right)-finite(b.Left), finite(b.Top)-finite(b.Bottom)) - 2*line}
	}
	m := r.matrix(path)
	var at [2]float64 // where the last line or curve ended
	low, high := [2]float64{math.Inf(1), math.Inf(1)}, [2]float64{math.Inf(-1), math.Inf(-1)}
	var curves [][4][2]float64 // start, control points and end
	var curve [][2]float64
	for i := range count.Count {
		segment, err := in.FPDFPath_GetPathSegment(&requests.FPDFPath_GetPathSegment{PageObject: path, Index: i})
		if !r.ok(err) {
			return outline{}
		}
		kind, err := in.FPDFPathSegment_GetType(&requests.FPDFPathSegment_GetType{PathSegment: segment.PathSegment})
		if !r.ok(err) {
			return outline{}
		}
		point, err := in.FPDFPathSegment_GetPoint(&requests.FPDFPathSegment_GetPoint{PathSegment: segment.PathSegment})
		if !r.ok(err) {
			return outline{}
		}
		x, y := finite(point.X), finite(point.Y)
		to := [2]float64{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
		if kind.Type == enums.FPDF_SEGMENT_BEZIERTO {
			if curve = append(curve, to); len(curve) < perCurve {
				continue
			}
			curves = append(curves, [4][2]float64{at, curve[0], curve[1], to})
			curve = nil
		}
		at = to
		for axis := range at {
			low[axis], high[axis] = min(low[axis], at[axis]), max(high[axis], at[axis])
		}
	}
	shape := outline{side: min(high[0]-low[0], high[1]-low[1])}
	if len(curves) != 4 {
		return shape
	}
	var sides []float64 // width and height of every curve
	for _, c := range curves {
		if !bulges(c, [2]float64{(low[0] + high[0]) / 2, (low[1] + high[1]) / 2}) {
			return shape
		}
		sides = append(sides, math.Abs(c[3][0]-c[0][0]), math.Abs(c[3][1]-c[0][1]))
	}
	if most := slices.Max(sides); most-slices.Min(sides) <= max(0.05, 0.02*most) {
		shape.radius = most
	}
	return shape
}

// bulges says whether a curve runs on the outer side of the line between its ends, seen from the middle.
func bulges(curve [4][2]float64, middle [2]float64) bool {
	var toCorner, toFirst, toSecond [2]float64 // from halfway between the ends
	for axis := range middle {
		start, end := curve[0][axis], curve[3][axis]
		corner := start
		if math.Abs(end-middle[axis]) > math.Abs(start-middle[axis]) {
			corner = end
		}
		half := (start + end) / 2
		toCorner[axis], toFirst[axis], toSecond[axis] = corner-half, curve[1][axis]-half, curve[2][axis]-half
	}
	along := func(v [2]float64) float64 { return v[0]*toCorner[0] + v[1]*toCorner[1] }
	return along(toFirst) > 0 && along(toSecond) > 0
}

func hex(c structs.FPDF_COLOR) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R&0xff, c.G&0xff, c.B&0xff)
}

// A line looks like "0 0 1 rg /Helv 12 Tf".
func parseDefaultAppearance(line string) (color string, size float64) {
	color, size = "#000000", 12
	fields := strings.Fields(strings.ReplaceAll(line, "/", " /"))
	numbers := func(at, count int) []float64 {
		if at < count {
			return nil
		}
		values := make([]float64, count)
		for i := range values {
			value, err := strconv.ParseFloat(fields[at-count+i], 64)
			if err != nil || math.IsNaN(value) {
				return nil
			}
			values[i] = value
		}
		return values
	}
	rgb := func(r, g, b float64) string {
		part := func(v float64) uint { return uint(math.Round(min(max(v, 0), 1) * 255)) }
		return hex(structs.FPDF_COLOR{R: part(r), G: part(g), B: part(b)})
	}
	for i, field := range fields {
		switch field {
		case "Tf":
			if v := numbers(i, 1); v != nil && v[0] > 0 && v[0] < 1e4 {
				size = v[0]
			}
		case "g":
			if v := numbers(i, 1); v != nil {
				color = rgb(v[0], v[0], v[0])
			}
		case "rg":
			if v := numbers(i, 3); v != nil {
				color = rgb(v[0], v[1], v[2])
			}
		case "k":
			if v := numbers(i, 4); v != nil {
				color = rgb((1-v[0])*(1-v[3]), (1-v[1])*(1-v[3]), (1-v[2])*(1-v[3]))
			}
		}
	}
	return color, size
}

func rect(r structs.FPDF_FS_RECTF) [4]float64 {
	x1, y1, x2, y2 := finite(r.Left), finite(r.Bottom), finite(r.Right), finite(r.Top)
	return [4]float64{min(x1, x2), min(y1, y2), max(x1, x2), max(y1, y2)}
}

// A file can have numbers that JSON has no form for.
func finite(v float32) float64 {
	if f := float64(v); !math.IsNaN(f) && !math.IsInf(f, 0) {
		return f
	}
	return 0
}

var datePattern = regexp.MustCompile(`^(?:D:)?(\d{4})(\d\d)?(\d\d)?(\d\d)?(\d\d)?(\d\d)?(?:([+-])(\d\d)'?(\d\d)?)?`)

// A PDF date looks like D:20260203040506+01'00'.
func parseDate(text string) time.Time {
	m := datePattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return time.Time{}
	}
	part := func(i, missing int) int {
		if n, err := strconv.Atoi(m[i]); err == nil {
			return n
		}
		return missing
	}
	offset := part(8, 0)*3600 + part(9, 0)*60
	if m[7] == "-" {
		offset = -offset
	}
	month, day := part(2, 1), part(3, 1)
	date := time.Date(part(1, 0), time.Month(month), day, part(4, 0), part(5, 0), part(6, 0), 0, time.FixedZone("", offset))
	if int(date.Month()) != month || date.Day() != day {
		return time.Time{}
	}
	// The offset can lead out of the years that JSON has a form for.
	if date = date.UTC(); date.Year() < 1 || date.Year() > 9999 {
		return time.Time{}
	}
	return date
}
