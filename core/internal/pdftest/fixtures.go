package pdftest

import (
	"bytes"
	"compress/zlib"
	"context"
	"fmt"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

const (
	UserPassword  = "reader"
	OwnerPassword = "owner"
)

func Fixtures() map[string]func() []byte {
	return map[string]func() []byte{
		"text.pdf":               func() []byte { return Text(500) },
		"links.pdf":              Links,
		"long-contents.pdf":      func() []byte { return Contents("", 12, 4) },
		"titled-contents.pdf":    func() []byte { return Contents("A Long Book", 30, 2) },
		"form.pdf":               Form,
		"form-bare.pdf":          BareForm,
		"buttons.pdf":            Buttons,
		"mixed.pdf":              Mixed,
		"few-larger.pdf":         FewLarger,
		"annotations.pdf":        Annotations,
		"patches.pdf":            Patches,
		"password.pdf":           Password,
		"locked.pdf":             Locked,
		"locked-annotations.pdf": func() []byte { return encrypt(Annotations(), "", model.PermissionsPrint) },
		"review.pdf":             Review,
		"image.pdf":              Image,
		"huge-page.pdf":          HugePage,
		"many-pages.pdf":         ManyPages,
		"cut-off.pdf":            CutOff,
		"bad-xref.pdf":           BadXref,
		"not-a-pdf.pdf":          NotAPDF,
	}
}

// On every page of Text, broken over two lines after "over".
const PhraseOverLines = "a phrase that runs over the end of a line"

var words = strings.Fields(`the page holds plain words set in lines that fill it from edge to edge so drawing it costs
about as much as a page of a book does while reading along one finds numbers names and short remarks between them`)

func Text(pages int) []byte {
	d := newDocument()
	for number := 1; number <= pages; number++ {
		var b strings.Builder
		b.WriteString(text("F2", 22, 56, 770, fmt.Sprintf("Chapter %d", number)))
		b.WriteString("0.2 0.4 0.7 RG 1.5 w 56 758 m 539 758 l S\n")
		for line := range 48 {
			var s string
			switch line {
			case 10:
				s = "Here is a phrase that runs over"
			case 11:
				s = "the end of a line, and more follows."
			default:
				s = sentence(number*48 + line)
			}
			b.WriteString(text("F1", 11, 56, 736-float64(line)*14.2, s))
		}
		b.WriteString(text("F1", 9, 280, 30, fmt.Sprintf("Page %d of %d", number, pages)))
		d.page(595.276, 841.89, "", b.String())
	}
	return d.finish("")
}

func sentence(seed int) string {
	var b strings.Builder
	for i := 0; b.Len() < 82; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(words[(seed*7+i*(1+seed%5))%len(words)])
	}
	return b.String()
}

// Every corner looks different, so a part taken from the wrong place shows.
func corners(left, bottom, right, top float64, name string) string {
	return fmt.Sprintf(`1 0 0 rg %g %g 30 30 re f
0 0.6 0 rg %g %g 30 30 re f
0 0 1 rg %g %g 30 30 re f
0.9 0.7 0 rg %g %g 30 30 re f
0.3 w 0 0 0 RG %g %g m %g %g l S
0 0 0 rg
%s`, left, bottom, right-30, bottom, left, top-30, right-30, top-30, left, bottom, right, top,
		text("F1", 14, left+40, (bottom+top)/2, name)+text("F2", 9, left+40, (bottom+top)/2-20, sentence(len(name))))
}

// Mixed has pages of different sizes, one for each rotation, and two with a shifted crop box.
func Mixed() []byte {
	d := newDocument()
	d.page(595, 842, "", corners(0, 0, 595, 842, "A4"))
	d.page(792, 612, "", corners(0, 0, 792, 612, "Letter, landscape"))
	d.page(842, 1191, "", corners(0, 0, 842, 1191, "A3"))
	d.page(298, 420, "", corners(0, 0, 298, 420, "A6"))
	for _, rotation := range []int{90, 180, 270} {
		d.page(595, 842, fmt.Sprintf("/Rotate %d", rotation), corners(0, 0, 595, 842, fmt.Sprintf("Turned by %d", rotation)))
	}
	d.page(700, 900, "/CropBox[60 80 500 700]", corners(60, 80, 500, 700, "Cropped"))
	d.page(700, 900, "/CropBox[60 80 500 700]/Rotate 90", corners(60, 80, 500, 700, "Cropped and turned"))
	return d.finish("")
}

// FewLarger has 40 pages of a book's size, except for a larger cover, a wide fold-out as page 20 and a tall last page.
func FewLarger() []byte {
	d := newDocument()
	for number := 1; number <= 40; number++ {
		width, height := 432.0, 648.0
		switch number {
		case 1:
			width, height = 595, 842
		case 20:
			width, height = 1500, 842
		case 40:
			width, height = 595, 1191
		}
		d.page(width, height, "", corners(0, 0, width, height, fmt.Sprintf("Page %d", number)))
	}
	return d.finish("")
}

// Links has a table of contents whose third entry points back to the first, and one link of each kind on
// page 1: to page 3, to the web, to a file, and one that starts a program.
func Links() []byte {
	d := newDocument()
	annots := d.reserve()
	for number := 1; number <= 5; number++ {
		attributes := ""
		content := text("F2", 20, 60, 760, fmt.Sprintf("Section %d", number))
		if number == 1 {
			attributes = fmt.Sprintf("/Annots %d 0 R", annots)
			for i, label := range []string{"To section 3", "Web page", "Local file", "Program"} {
				content += text("F1", 12, 60, 700-float64(i)*30, label)
			}
		}
		d.page(595, 842, attributes, content)
	}
	link := func(i int, target string) int {
		y := 696 - i*30
		return d.add("<</Type/Annot/Subtype/Link/Border[0 0 0]/Rect[56 %d 180 %d]%s>>", y, y+18, target)
	}
	d.set(annots, "[%d 0 R %d 0 R %d 0 R %d 0 R]",
		link(0, fmt.Sprintf("/Dest[%d 0 R/XYZ 60 780 0]", d.kids[2])),
		link(1, "/A<</S/URI/URI(https://example.org/page)>>"),
		link(2, "/A<</S/URI/URI(file:///etc/hostname)>>"),
		link(3, "/A<</S/Launch/F(/usr/bin/true)>>"))

	outline, first, child, second, third := d.reserve(), d.reserve(), d.reserve(), d.reserve(), d.reserve()
	entry := func(number int, title string, page, parent int, rest string) {
		d.set(number, "<</Title(%s)/Parent %d 0 R/Dest[%d 0 R/XYZ 0 780 0]%s>>", title, parent, d.kids[page], rest)
	}
	d.set(outline, "<</Type/Outlines/First %d 0 R/Last %d 0 R/Count 3>>", first, third)
	entry(first, "Section 1", 0, outline, fmt.Sprintf("/Next %d 0 R/First %d 0 R/Last %d 0 R/Count 1", second, child, child))
	entry(child, "Section 2", 1, first, "")
	entry(second, "Section 3", 2, outline, fmt.Sprintf("/Prev %d 0 R/Next %d 0 R", first, third))
	entry(third, "Section 4", 3, outline, fmt.Sprintf("/Prev %d 0 R/Next %d 0 R", second, first))
	return d.finish(fmt.Sprintf("/Outlines %d 0 R/OpenAction<</S/JavaScript/JS(app.alert\\(1\\))>>", outline))
}

// Contents has a page for every entry of its table of contents: chapters with sections, below one title unless it is
// empty.
func Contents(title string, chapters, sections int) []byte {
	d := newDocument()
	page := func(heading string) int {
		return d.page(595, 842, "", text("F2", 20, 60, 760, heading))
	}
	type node struct {
		title    string
		page     int
		children []node
	}
	var list []node
	for c := 1; c <= chapters; c++ {
		name := fmt.Sprintf("Chapter %d", c)
		chapter := node{title: name, page: page(name)}
		for s := 1; s <= sections; s++ {
			name := fmt.Sprintf("Section %d.%d", c, s)
			chapter.children = append(chapter.children, node{title: name, page: page(name)})
		}
		list = append(list, chapter)
	}
	if title != "" {
		list = []node{{title: title, page: d.kids[0], children: list}}
	}
	var write func(parent int, nodes []node) string
	write = func(parent int, nodes []node) string {
		numbers := make([]int, len(nodes))
		for i := range numbers {
			numbers[i] = d.reserve()
		}
		for i, n := range nodes {
			rest := ""
			if i > 0 {
				rest += fmt.Sprintf("/Prev %d 0 R", numbers[i-1])
			}
			if i+1 < len(nodes) {
				rest += fmt.Sprintf("/Next %d 0 R", numbers[i+1])
			}
			if len(n.children) > 0 {
				rest += write(numbers[i], n.children)
			}
			d.set(numbers[i], "<</Title(%s)/Parent %d 0 R/Dest[%d 0 R/XYZ 0 780 0]%s>>", n.title, parent, n.page, rest)
		}
		return fmt.Sprintf("/First %d 0 R/Last %d 0 R/Count %d", numbers[0], numbers[len(numbers)-1], len(numbers))
	}
	outline := d.reserve()
	d.set(outline, "<</Type/Outlines%s>>", write(outline, list))
	return d.finish(fmt.Sprintf("/Outlines %d 0 R", outline))
}

// Annotations has on page 1 a highlight without an appearance, a note with its popup, a stamp with an appearance, a
// square and a reply to the highlight.
func Annotations() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots),
		text("F2", 20, 60, 760, "Reviewed page")+text("F1", 12, 60, 700, "This line is highlighted by another program."))
	d.page(595, 842, "", text("F2", 20, 60, 760, "Page without annotations"))
	page := d.kids[0]
	common := "/T(Another Reader)/M(D:20260203040506Z)/CreationDate(D:20260203040506Z)/F 4"
	highlight := d.add("<</Type/Annot/Subtype/Highlight/P %d 0 R/NM(highlight-1)/Rect[58 696 310 714]/QuadPoints[58 714 310 714 58 696 310 696]/C[1 0.85 0.2]/Contents(Check this line)%s>>", page, common)
	note, popup := d.reserve(), d.reserve()
	d.set(note, "<</Type/Annot/Subtype/Text/P %d 0 R/NM(note-1)/Rect[400 690 420 710]/Name/Comment/C[1 0.8 0]/Contents(A remark in the margin\\nwith a second line)/Popup %d 0 R%s>>", page, popup, common)
	d.set(popup, "<</Type/Annot/Subtype/Popup/P %d 0 R/Rect[430 600 580 710]/Parent %d 0 R/Open false>>", page, note)
	appearance := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 120 40]/Resources<<>>", "0.8 0.1 0.1 RG 3 w 2 2 116 36 re S 0.8 0.1 0.1 rg 20 14 80 12 re f")
	stamp := d.add("<</Type/Annot/Subtype/Stamp/P %d 0 R/NM(stamp-1)/Rect[60 560 180 600]/AP<</N %d 0 R>>/Contents(Approved)%s>>", page, appearance, common)
	square := d.add("<</Type/Annot/Subtype/Square/P %d 0 R/NM(square-1)/Rect[250 540 350 610]/C[0 0.3 0.8]/BS<</W 2>>/Contents(Look here)%s>>", page, common)
	reply := d.add("<</Type/Annot/Subtype/Text/P %d 0 R/NM(reply-1)/Rect[320 690 340 710]/IRT %d 0 R/RT/R/Contents(Done)%s>>", page, highlight, common)
	d.set(annots, "[%d 0 R %d 0 R %d 0 R %d 0 R %d 0 R %d 0 R]", highlight, note, popup, stamp, square, reply)
	return d.finish("")
}

// LongComments has two pages whose annotations repeat more text than is read, around one with a single note.
func LongComments() []byte {
	d := newDocument()
	comment := d.add("(%s)", strings.Repeat("A", 1<<20))
	long := d.add("<</Type/Annot/Subtype/Text/Contents %d 0 R/Rect[0 0 9 9]>>", comment)
	short := d.add("<</Type/Annot/Subtype/Text/Contents(short)/Rect[0 0 9 9]>>")
	for _, annots := range []string{
		strings.Repeat(fmt.Sprintf("%d 0 R ", long), 100), fmt.Sprintf("%d 0 R", short), strings.Repeat(fmt.Sprintf("%d 0 R ", long), 100),
	} {
		d.page(200, 200, "/Annots["+annots+"]", "")
	}
	return d.finish("")
}

// Patches has a page like a cleaned scan: three specks under white shapes without a comment, and below them shapes that
// are no patches. On page 2 the author says what each shape is, and starts with "Patch" where it is one.
func Patches() []byte {
	d := newDocument()
	annots := d.reserve()
	content := text("F2", 20, 60, 760, "Scanned page")
	for i := range 3 {
		content += fmt.Sprintf("0 0 0 rg %d 690 10 10 re f\n", 70+i*100)
	}
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), content+text("F1", 12, 60, 640, "Shapes that aren't patches are below."))
	const common = "/T(Scan Cleaner)/M(D:20040506070809Z)/F 4"
	const white = "/C[1 1 1]/IC[1 1 1]"
	var refs strings.Builder
	shape := func(kind string, x, y int, entries string) {
		fmt.Fprintf(&refs, "%d 0 R ", d.add("<</Type/Annot/Subtype/%s/Rect[%d %d %d %d]%s%s>>", kind, x, y, x+30, y+30, entries, common))
	}
	appearance := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 30 30]/Resources<<>>", "1 g 1 G 1 1 28 28 re B")
	shape("Square", 60, 680, white)
	shape("Square", 160, 680, fmt.Sprintf("%s/AP<</N %d 0 R>>", white, appearance))
	shape("Circle", 260, 680, white+"/Contents( )")
	shape("Square", 60, 580, white+"/Contents(Look here)")
	shape("Square", 110, 580, "/C[0 0 0]/IC[1 1 1]")
	shape("Circle", 160, 580, "/C[0 0.3 0.8]")
	shape("Line", 210, 580, "/C[0 0.3 0.8]/L[210 580 240 610]")
	shape("Polygon", 260, 580, "/C[0 0.3 0.8]/Vertices[260 580 290 580 275 610]")
	shape("PolyLine", 310, 580, "/C[0 0.3 0.8]/Vertices[310 580 340 580 325 610]")
	shape("Stamp", 360, 580, "")
	shape("Highlight", 410, 580, "/C[1 0.85 0.2]")
	d.set(annots, "[%s]", refs.String())
	d.nearlyPatches()
	return d.finish("")
}

func (d *document) nearlyPatches() {
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F2", 20, 60, 760, "Nearly patches"))
	var refs strings.Builder
	count := 0
	add := func(format string, args ...any) int {
		number := d.add(format, args...)
		fmt.Fprintf(&refs, "%d 0 R ", number)
		return number
	}
	shape := func(what, entries string) int {
		x, y := 60+count%8*60, 680-count/8*60
		count++
		return add("<</Type/Annot/Subtype/Square/Rect[%d %d %d %d]/C[1 1 1]/IC[1 1 1]/F 4/T(%s)%s>>", x, y, x+30, y+30, what, entries)
	}
	form := func(resources, content string) int {
		return d.stream("/Type/XObject/Subtype/Form/BBox[0 0 30 30]/Resources<<"+resources+">>", content)
	}
	drawn := func(what, resources, content string) {
		shape(what, fmt.Sprintf("/AP<</N %d 0 R>>", form(resources, content)))
	}
	nested := func(forms int, content string) (resources, outer string) {
		for range forms {
			resources, content = fmt.Sprintf("/XObject<</In %d 0 R>>", form(resources, content)), "/In Do"
		}
		return resources, content
	}
	const area = "1 g 1 G 1 1 28 28 re B "
	const bar = "1 0 0 rg 0 0 30 4 re f"

	resources, content := nested(1, area)
	drawn("Patch in a nested form", resources, content)
	add("<</Type/Annot/Subtype/Popup/Rect[400 700 500 760]/Parent %d 0 R/Open false>>", shape("Patch with an empty popup", ""))

	transparent := shape("Transparent", "/CA 0.3")
	drawn("Drawn transparent", "/ExtGState<</G<</ca 0.3/CA 0.3>>>>", "/G gs "+area)
	drawn("Multiplied", "/ExtGState<</G<</BM/Multiply>>>>", "/G gs "+area)
	drawn("Red line", "", "1 g 0 0 30 30 re f 1 0 0 RG 3 w 3 3 24 24 re S")
	drawn("Second line is red", "", area+"1 0 0 RG 3 w 3 3 24 24 re S")
	drawn("Red bar", "", area+bar)
	drawn("Written on", fmt.Sprintf("/Font<</F1 %d 0 R>>", d.regular), area+text("F1", 12, 2, 10, "Hi"))
	drawn("Line without an area", "", "1 G 1 1 28 28 re S")
	drawn("Nothing drawn", "", "")
	resources, content = nested(1, area+bar)
	drawn("Red bar in a nested form", resources, content)
	resources, content = nested(6, bar)
	drawn("Red bar in many forms", resources, area+content)
	drawn("Red bar after many areas", "", strings.Repeat(area, 80)+bar)
	tile := d.stream("/Type/Pattern/PatternType 1/PaintType 1/TilingType 1/BBox[0 0 10 10]/XStep 10/YStep 10/Resources<<>>", "1 0 0 rg 0 0 5 5 re f")
	drawn("Pattern", fmt.Sprintf("/Pattern<</P %d 0 R>>", tile), "/Pattern cs /P scn 0 0 30 30 re f")

	shape("Formatted comment", "/RC(<body><p>Formatted words</p></body>)")
	add("<</Type/Annot/Subtype/Popup/Rect[400 600 500 660]/Parent %d 0 R/Contents(Words in the popup)>>", shape("Comment in the popup", ""))
	add("<</Type/Annot/Subtype/Text/Rect[400 500 420 520]/IRT %d 0 R/RT/R/Contents(A reply)/T(Reader)/F 4>>", shape("Replied to", ""))
	shape("Itself a reply", fmt.Sprintf("/IRT %d 0 R/RT/R", transparent))
	d.set(annots, "[%s]", refs.String())
}

func Image() []byte {
	const side = 600
	raw := make([]byte, 0, side*side*3)
	for y := range side {
		for x := range side {
			raw = append(raw, byte(x*255/side), byte(y*255/side), byte((x/20+y/20)%2*255))
		}
	}
	var packed bytes.Buffer
	z := zlib.NewWriter(&packed)
	_, _ = z.Write(raw)
	_ = z.Close()

	d := newDocument()
	image := d.stream(fmt.Sprintf("/Type/XObject/Subtype/Image/Width %d/Height %d/ColorSpace/DeviceRGB/BitsPerComponent 8/Filter/FlateDecode", side, side), packed.String())
	content := d.stream("", "q 595 0 0 842 0 0 cm /Im1 Do Q")
	d.kids = append(d.kids, d.add("<</Type/Page/Parent %d 0 R/MediaBox[0 0 595 842]/Resources<</XObject<</Im1 %d 0 R>>>>/Contents %d 0 R>>", d.tree, image, content))
	return d.finish("")
}

// HugePage has one page of 14,400 points a side, the largest PDF 1.7 allows.
func HugePage() []byte {
	d := newDocument()
	d.page(14400, 14400, "", corners(0, 0, 14400, 14400, "Huge")+text("F1", 900, 1000, 7000, "Huge page"))
	return d.finish("")
}

// ManyPages has three pages and claims a million.
func ManyPages() []byte {
	d := newDocument()
	for i := range 3 {
		d.page(595, 842, "", text("F1", 20, 60, 760, fmt.Sprintf("Page %d", i+1)))
	}
	return d.finishCount(1_000_000, "")
}

func CutOff() []byte {
	whole := Text(20)
	return whole[:len(whole)*6/10]
}

// Readers find the objects by searching for them.
func BadXref() []byte {
	whole := Text(3)
	at := bytes.LastIndex(whole, []byte("startxref"))
	return append(bytes.Clone(whole[:at]), "startxref\n17\n%%EOF\n"...)
}

func NotAPDF() []byte { return []byte("This is a plain text file with a misleading name.\n") }

func Password() []byte { return encrypt(Text(3), UserPassword, model.PermissionsAll) }

// Locked opens without a password and forbids every change.
func Locked() []byte { return encrypt(Text(3), "", model.PermissionsPrint) }

func encrypt(plain []byte, user string, permissions model.PermissionFlags) []byte {
	conf, err := api.LoadConfiguration(api.ConfigurationOptions{Mode: api.ConfigurationModeStateless})
	if err != nil {
		panic(fmt.Sprintf("encrypt fixture: %v", err))
	}
	conf.UserPW, conf.OwnerPW = user, OwnerPassword
	conf.EncryptUsingAES, conf.EncryptKeyLength = true, 256
	conf.Permissions = permissions
	var out bytes.Buffer
	if err := api.Encrypt(context.Background(), bytes.NewReader(plain), &out, conf); err != nil {
		panic(fmt.Sprintf("encrypt fixture: %v", err))
	}
	return out.Bytes()
}
