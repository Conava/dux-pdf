package typeset

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	stdlog "log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/duxlabs-dev/dux-go/atomicfile"
	"github.com/duxlabs-dev/dux-go/log"
	"github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	"github.com/go-text/typesetting/fontscan"
	"golang.org/x/image/font/gofont/goregular"
)

// It has to change with the fields of indexedFile and indexedFace, and with the fonts that are left out.
const indexVersion = 5

// Files without a usable font are listed too, so they aren't read again.
type indexedFile struct {
	Path          string
	Size, ModTime int64
	Faces         []indexedFace
	// A file that could not be read is tried again on every scan and not saved.
	unread bool
}

type indexedFace struct {
	Index  int
	Family string
	// 0 for an upright regular face, growing with the distance from it.
	Style float64
	// A face can have several. With color layers or SVG, some glyphs may have an empty outline. Color is for the layers
	// that can be painted into pictures.
	Outlines, Pictures, Layers, Color bool
	Runes                             [][2]rune
}

type family struct {
	name, key string
	file      string // empty for the built-in font
	index     int
	outlines  bool
	pictures  bool
	layers    bool
	color     bool
	runes     [][2]rune
	face      *font.Face
	costs     []uint32          // of the TrueType glyphs, from checkGlyphs
	empty     map[font.GID]bool // whether an emoji's outline has nothing in it
	broken    bool
	unread    bool // broken only because the file could not be read
}

type catalog struct {
	families []*family // the built-in font is the last one
	builtIn  *family
	ranked   map[string][]*family
}

// fontconfig's configuration includes fonts installed only for the user.
func systemFolders() []string {
	folders, err := fontscan.DefaultFontDirectories(stdlog.New(io.Discard, "", 0))
	if err != nil {
		log.Warnf("looking for font folders: %v", err)
	}
	return folders
}

type fontIndex struct {
	Version int
	Files   []indexedFile
}

// The checksum in front finds damage that still decodes, which could otherwise hide a font for good.
func readIndex(path string) []indexedFile {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 4 || binary.BigEndian.Uint32(data) != crc32.ChecksumIEEE(data[4:]) {
		return nil
	}
	var index fontIndex
	if err := gob.NewDecoder(bytes.NewReader(data[4:])).Decode(&index); err != nil || index.Version != indexVersion {
		return nil
	}
	return index.Files
}

func writeIndex(path string, files []indexedFile) {
	files = slices.DeleteFunc(slices.Clone(files), func(f indexedFile) bool { return f.unread })
	out := bytes.NewBuffer(make([]byte, 4))
	err := gob.NewEncoder(out).Encode(fontIndex{indexVersion, files})
	if err == nil {
		data := out.Bytes()
		binary.BigEndian.PutUint32(data, crc32.ChecksumIEEE(data[4:]))
		err = atomicfile.WriteFileMkdir(path, data, 0o600, 0o755)
	}
	if err != nil {
		log.Warnf("keeping the font list, it will be built again next time: %v", err)
	}
}

// changed says whether other fonts can be used than before.
func scan(folders []string, known []indexedFile) (files []indexedFile, changed bool) {
	type identity struct {
		path          string
		size, modTime int64
	}
	old := make(map[identity]indexedFile, len(known))
	for _, f := range known {
		old[identity{f.Path, f.Size, f.ModTime}] = f
	}
	readable := 0
	visited := map[string]bool{}
	var walk func(dir string)
	walk = func(dir string) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || visited[real] {
			return
		}
		visited[real] = true
		entries, _ := os.ReadDir(real)
		for _, e := range entries {
			path := filepath.Join(real, e.Name())
			info, err := os.Stat(path)
			switch {
			case err != nil:
			case info.IsDir():
				walk(path)
			case info.Mode().IsRegular() && slices.Contains([]string{".ttf", ".otf", ".ttc", ".otc"}, strings.ToLower(filepath.Ext(path))):
				id := identity{path, info.Size(), info.ModTime().UnixNano()}
				f, ok := old[id]
				if !ok || f.unread {
					faces, unread := readFaces(path)
					f = indexedFile{path, id.size, id.modTime, faces, unread}
					changed = changed || !unread
				}
				if !f.unread {
					readable++
				}
				files = append(files, f)
			}
		}
	}
	for _, dir := range folders {
		walk(dir)
	}
	for _, f := range known {
		if !f.unread {
			readable--
		}
	}
	return files, changed || readable != 0
}

type fontSource struct {
	*os.File
	err error
}

func (f *fontSource) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	return n, f.note(err)
}

func (f *fontSource) ReadAt(p []byte, at int64) (int, error) {
	n, err := f.File.ReadAt(p, at)
	return n, f.note(err)
}

func (f *fontSource) note(err error) error {
	if err != nil && !errors.Is(err, io.EOF) {
		f.err = err
	}
	return err
}

// errUnread marks errors of the file rather than of the font in it.
var errUnread = errors.New("reading font file")

// An empty path means the built-in font.
func withFont(path string, fn func([]*opentype.Loader) error) error {
	var file opentype.Resource = bytes.NewReader(goregular.TTF)
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("%w: %w", errUnread, err)
		}
		defer f.Close()
		file = &fontSource{File: f}
	}
	err := guard(func() error {
		loaders, err := opentype.NewLoaders(file)
		if err != nil {
			return err
		}
		return fn(loaders)
	})
	if f, ok := file.(*fontSource); ok && f.err != nil {
		return fmt.Errorf("%w: %w", errUnread, f.err)
	}
	return err
}

func readFaces(path string) (faces []indexedFace, unread bool) {
	err := withFont(path, func(loaders []*opentype.Loader) error {
		for i, ld := range loaders {
			has := func(names ...string) bool {
				return slices.ContainsFunc(names, func(name string) bool { return ld.HasTable(opentype.MustNewTag(name)) })
			}
			outlines, pictures := has("glyf", "CFF ", "CFF2"), has("CBDT", "sbix")
			if !outlines && !pictures {
				continue
			}
			runes, err := coverage(ld)
			if err != nil {
				continue
			}
			about, _ := font.Describe(ld, nil)
			style := math.Abs(float64(about.Aspect.Weight - font.WeightNormal))
			if has("fvar") {
				style = 0 // set to regular when it is loaded
			}
			if about.Aspect.Stretch != font.StretchNormal {
				style += 1000
			}
			if about.Aspect.Style != font.StyleNormal {
				style += 2000
			}
			faces = append(faces, indexedFace{i, about.Family, style, outlines, pictures, has("COLR", "SVG "), has("COLR") && has("CPAL"), runes})
		}
		return nil
	})
	if err != nil {
		log.Debugf("skipping font %s: %v", path, err)
	}
	return faces, errors.Is(err, errUnread)
}

func coverage(ld *opentype.Loader) ([][2]rune, error) {
	raw, err := ld.RawTable(opentype.MustNewTag("cmap"))
	if err != nil {
		return nil, err
	}
	table, _, err := tables.ParseCmap(raw)
	if err != nil {
		return nil, err
	}
	cmap, _, err := font.ProcessCmap(table, tables.FPNone)
	if err != nil {
		return nil, err
	}
	var all [][2]rune
	if ranger, ok := cmap.(font.CmapRuneRanger); ok {
		all = ranger.RuneRanges(nil)
	} else {
		for it := cmap.Iter(); it.Next(); {
			r, _ := it.Char()
			all = append(all, [2]rune{r, r})
		}
	}
	slices.SortFunc(all, func(a, b [2]rune) int { return cmp.Compare(a[0], b[0]) })
	merged := all[:0]
	for _, r := range all {
		if n := len(merged); n > 0 && r[0] <= merged[n-1][1]+1 {
			merged[n-1][1] = max(merged[n-1][1], r[1])
		} else {
			merged = append(merged, r)
		}
	}
	return slices.Clone(merged), nil // the library's list is several times larger
}

func newCatalog(files []indexedFile) *catalog {
	c := &catalog{ranked: map[string][]*family{}}
	best := map[string]float64{}
	byKey := map[string]*family{}
	for _, file := range files {
		for _, f := range file.Faces {
			key := font.NormalizeFamily(f.Family)
			// These draw a box or nothing for every character.
			if key == "" || strings.Contains(key, "lastresort") || strings.Contains(key, "adobeblank") {
				continue
			}
			fam := byKey[key]
			if fam == nil {
				fam = &family{}
				byKey[key] = fam
				c.families = append(c.families, fam)
			} else if best[key] <= f.Style {
				continue
			}
			best[key] = f.Style
			*fam = newFamily(file.Path, f)
		}
	}
	// Not merged with an installed font of the same name, because that one can disappear or be broken.
	faces, _ := readFaces("")
	builtIn := newFamily("", faces[0])
	c.builtIn = &builtIn
	c.families = append(c.families, c.builtIn)
	return c
}

func newFamily(path string, f indexedFace) family {
	return family{
		name: f.Family, key: font.NormalizeFamily(f.Family), file: path, index: f.Index,
		outlines: f.Outlines, pictures: f.Pictures, layers: f.Layers, color: f.Color, runes: f.Runes,
	}
}

func (f *family) load() *font.Face {
	if f.face != nil || f.broken {
		return f.face
	}
	err := withFont(f.file, func(loaders []*opentype.Loader) error {
		if f.index >= len(loaders) {
			return errors.New("the file has changed")
		}
		ft, err := font.NewFont(loaders[f.index])
		var costs []uint32
		if err == nil {
			costs, err = checkGlyphs(loaders[f.index])
		}
		if err != nil {
			return err
		}
		face := font.NewFace(ft)
		face.SetVariations([]font.Variation{{Tag: opentype.MustNewTag("wght"), Value: float32(font.WeightNormal)}})
		f.face, f.costs, f.empty = face, costs, map[font.GID]bool{}
		return nil
	})
	if err != nil {
		f.drop(err)
		f.unread = errors.Is(err, errUnread)
	}
	return f.face
}

// What decoding one glyph may take, in points and components. A composite glyph can multiply its parts without end.
const maxGlyphCost = 100_000

// checkGlyphs finds the TrueType glyphs that go-text would leave out without an error, or that would take it very long,
// and returns what each one costs.
func checkGlyphs(ld *opentype.Loader) ([]uint32, error) {
	glyf, err := ld.RawTable(opentype.MustNewTag("glyf"))
	if err != nil {
		return nil, nil // another kind of font
	}
	head, _, err := font.LoadHeadTable(ld, nil)
	if err != nil {
		return nil, err
	}
	raw, err := ld.RawTable(opentype.MustNewTag("maxp"))
	if err != nil {
		return nil, err
	}
	maxp, _, err := tables.ParseMaxp(raw)
	if err != nil {
		return nil, err
	}
	raw, err = ld.RawTable(opentype.MustNewTag("loca"))
	if err != nil {
		return nil, err
	}
	loca, err := tables.ParseLoca(raw, int(maxp.NumGlyphs), head.IndexToLocFormat == 1)
	if err != nil {
		return nil, err
	}
	glyphs, err := tables.ParseGlyf(glyf, loca)
	if err != nil {
		return nil, err
	}
	return glyphCosts(glyphs)
}

func glyphCosts(glyphs tables.Glyf) ([]uint32, error) {
	const phantoms = 4 // go-text adds these to every glyph
	costs, points := make([]uint32, len(glyphs)), make([]uint32, len(glyphs))
	open := make([]bool, len(glyphs))
	var visit func(id int) error
	visit = func(id int) error {
		if costs[id] > 0 {
			return nil
		}
		if open[id] {
			return fmt.Errorf("glyph %d is part of itself", id)
		}
		open[id] = true
		cost, own := phantoms, 0
		switch g := glyphs[id].Data.(type) {
		case tables.SimpleGlyph:
			own = len(g.Points)
			cost += own
		case tables.CompositeGlyph:
			for _, part := range g.Glyphs {
				child := int(part.GlyphIndex)
				if child >= len(glyphs) {
					cost += phantoms
					continue
				}
				if err := visit(child); err != nil {
					return err
				}
				// The points of a part are copied once more here.
				cost += 1 + int(costs[child]) + int(points[child])
				own += int(points[child])
				if cost > maxGlyphCost {
					break
				}
			}
		}
		if cost > maxGlyphCost {
			return fmt.Errorf("glyph %d has too many parts", id)
		}
		costs[id], points[id] = uint32(cost), uint32(own)
		return nil
	}
	for id := range glyphs {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return costs, nil
}

// The font is out of use until the installed fonts change.
func (f *family) drop(reason error) {
	f.face, f.broken = nil, true
	log.Warnf("not using the font %s in %s: %v", f.name, f.file, reason)
}

// glyph loads the font only when its list has the character.
func (t *typesetter) glyph(f *family, r rune) (font.GID, bool) {
	_, ok := slices.BinarySearchFunc(f.runes, r, func(span [2]rune, r rune) int {
		switch {
		case span[1] < r:
			return -1
		case span[0] > r:
			return 1
		}
		return 0
	})
	if !ok || t.face(f) == nil {
		return 0, false
	}
	// Some fonts list characters they only have the box for unknown ones for.
	id, ok := f.face.NominalGlyph(r)
	return id, ok && id != 0
}

// emptyEmoji says whether a color or SVG font has the character, so that it is known, even if it can't be drawn.
func (t *typesetter) emptyEmoji(r rune) bool {
	return slices.ContainsFunc(t.fonts.families, func(f *family) bool {
		if !f.layers {
			return false
		}
		_, ok := t.glyph(f, r)
		return ok
	})
}

func (t *typesetter) draws(f *family, r rune) bool {
	id, ok := t.glyph(f, r)
	if !ok {
		return false
	}
	if !f.layers && !f.pictures {
		return true
	}
	empty, known := f.empty[id]
	if !known {
		if int(id) < len(f.costs) {
			t.points += int(f.costs[id])
		}
		if t.points > maxLayoutPoints {
			return true // nothing more is decoded, and build gives up
		}
		outline, _ := f.face.GlyphDataOutline(id)
		empty = len(outline.Segments) == 0
		f.empty[id] = empty
	}
	return !empty
}

// Normalized family names. The Chinese ones are per region, because the same character is drawn differently in each.
var preferred = map[string][]string{
	"Latin": {
		"notosans", "liberationsans", "dejavusans", "adwaitasans", "cantarell", "inter", "ubuntu", "opensans", "roboto",
		"arimo", "arial", "helvetica", "freesans",
	},
	"Common": {"notosanssymbols", "notosanssymbols2", "notosansmath", "dejavusans"},
	"emoji":  {"notocoloremoji"},
	"zh-cn":  {"notosanscjksc", "notosanssc", "sourcehansanssc", "sourcehansanscn", "wenquanyimicrohei", "wenquanyizenhei"},
	"zh-tw":  {"notosanscjktc", "notosanstc", "sourcehansanstc", "sourcehansanstw"},
	"zh-hk":  {"notosanscjkhk", "notosanshk", "sourcehansanshc", "sourcehansanshk", "notosanscjktc", "notosanstc"},
	"ja":     {"notosanscjkjp", "notosansjp", "sourcehansansjp", "sourcehansans", "ipaexgothic", "ipagothic", "vlgothic"},
	"ko":     {"notosanscjkkr", "notosanskr", "sourcehansanskr", "sourcehansansk", "nanumgothic"},
}

// rank puts the preferred fonts first, then sans-serif ones, then the rest, and among those the ones that cover more of
// the script. script is a name from unicode.Scripts, a region from preferred, or "emoji".
func (c *catalog) rank(script string) []*family {
	if list, ok := c.ranked[script]; ok {
		return list
	}
	names, table := preferred[script], unicode.Scripts[script]
	switch script {
	case "zh-cn", "zh-tw", "zh-hk", "ja":
		table = unicode.Han
	case "ko":
		table = unicode.Hangul
	case "emoji":
		table = emojiPresentation
	}
	if names == nil {
		names = []string{"notosans" + strings.ToLower(strings.ReplaceAll(script, "_", ""))}
	}
	type entry struct {
		*family
		place, kind, covered int
	}
	var entries []entry
	for _, f := range c.families {
		if script == "emoji" && !f.pictures && !f.color || script != "emoji" && !f.outlines {
			continue
		}
		e := entry{family: f, place: slices.Index(names, f.key)}
		if e.place < 0 {
			e.place = len(names)
		}
		if e.covered = overlap(f.runes, table); e.covered == 0 && table != nil {
			continue
		}
		switch {
		case strings.Contains(f.key, "mono") || strings.Contains(f.key, "serif"):
			e.kind = 2
		case !strings.Contains(f.key, "sans"):
			e.kind = 1
		}
		// Pictures that come with a font before ones that have to be painted.
		if script == "emoji" && !f.pictures {
			e.kind += 3
		}
		entries = append(entries, e)
	}
	slices.SortFunc(entries, func(a, b entry) int {
		return cmp.Or(a.place-b.place, a.kind-b.kind, b.covered-a.covered, len(a.key)-len(b.key), strings.Compare(a.key, b.key), strings.Compare(b.file, a.file))
	})
	list := make([]*family, len(entries))
	for i, e := range entries {
		list[i] = e.family
	}
	c.ranked[script] = list
	return list
}

func overlap(runes [][2]rune, table *unicode.RangeTable) (n int) {
	if table == nil {
		return 0
	}
	count := func(lo, hi, stride rune) {
		i, _ := slices.BinarySearchFunc(runes, lo, func(span [2]rune, r rune) int { return cmp.Compare(span[1], r) })
		for ; i < len(runes) && runes[i][0] <= hi; i++ {
			from, to := max(lo, runes[i][0]), min(hi, runes[i][1])
			// The first member of the range at or after from.
			if from += (stride - (from-lo)%stride) % stride; from <= to {
				n += int((to-from)/stride) + 1
			}
		}
	}
	for _, r := range table.R16 {
		count(rune(r.Lo), rune(r.Hi), rune(r.Stride))
	}
	for _, r := range table.R32 {
		count(rune(r.Lo), rune(r.Hi), rune(r.Stride))
	}
	return n
}
