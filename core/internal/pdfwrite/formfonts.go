package pdfwrite

import (
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	removal "github.com/Conava/dux-pdf/core/internal/redact"
)

// formFonts are for what somebody types into a field later. One from the file only has the characters that were used,
// and tells about them, so a font that every program has takes its place. The looks that fields have now keep theirs.
func (w *writer) formFonts() error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	form, err := lenient[types.Dict](w.file, catalog["AcroForm"])
	if err != nil {
		return err
	}
	resources, err := lenient[types.Dict](w.file, form["DR"])
	if resources == nil || err != nil {
		return err
	}
	left := types.Dict{}
	for _, kind := range []struct {
		name string
		make func(o types.Dict) (types.Dict, error)
	}{{"Font", w.formFont}, {"Encoding", w.formEncoding}} {
		list, err := lenient[types.Dict](w.file, resources[kind.name])
		if err != nil {
			return err
		}
		made := types.Dict{}
		for name, o := range list {
			old, err := lenient[types.Dict](w.file, o)
			if err != nil {
				return err
			}
			if old == nil {
				continue
			}
			if made[name], err = kind.make(old); err != nil {
				return err
			}
			if made[name].(types.Dict) == nil {
				delete(made, name)
			}
		}
		if len(made) > 0 {
			left[kind.name] = made
		}
	}
	if w.same(left, resources, 0) {
		return nil
	}
	form["DR"] = left
	w.rewriteEntry(catalog["AcroForm"])
	return w.spend(elements(left, 0))
}

func (w *writer) formFont(old types.Dict) (types.Dict, error) {
	kind, _ := old["Subtype"].(types.Name)
	name, _ := old["BaseFont"].(types.Name)
	descriptor, err := lenient[types.Dict](w.file, old["FontDescriptor"])
	if err != nil {
		return nil, err
	}
	simple := kind == "Type1" || kind == "TrueType" || kind == "MMType1"
	inFile := descriptor["FontFile"] != nil || descriptor["FontFile2"] != nil || descriptor["FontFile3"] != nil
	made := types.Dict{"Type": types.Name("Font"), "Subtype": kind, "BaseFont": name}
	if !simple || inFile || !removal.IsStandard(string(name)) {
		// Its width and style at least.
		flags, _ := descriptor["Flags"].(types.Integer)
		made["Subtype"], made["BaseFont"] = types.Name("Type1"), types.Name(standInFor(string(name), int(flags)))
	}
	switch encoding, err := w.Dereference(old["Encoding"]); encoding := encoding.(type) {
	case types.Name:
		if err == nil && slices.Contains([]types.Name{"WinAnsiEncoding", "MacRomanEncoding", "StandardEncoding"}, encoding) {
			made["Encoding"] = encoding
		}
	case types.Dict:
		if own, err := w.formEncoding(encoding); err != nil {
			return nil, err
		} else if own != nil {
			made["Encoding"] = own
		}
	}
	if made["Encoding"] == nil && made["BaseFont"] != types.Name("Symbol") && made["BaseFont"] != types.Name("ZapfDingbats") {
		made["Encoding"] = types.Name("WinAnsiEncoding")
	}
	return made, w.ctx.Err()
}

func standInFor(name string, flags int) string {
	const fixed, serif, italic, bold = 1, 2, 64, 1 << 18
	lower := strings.ToLower(name)
	isBold := flags&bold != 0 || strings.Contains(lower, "bold")
	isItalic := flags&italic != 0 || strings.Contains(lower, "italic") || strings.Contains(lower, "oblique")
	style := 0
	if isBold {
		style = 1
	}
	if isItalic {
		style += 2
	}
	switch {
	case flags&fixed != 0:
		return []string{"Courier", "Courier-Bold", "Courier-Oblique", "Courier-BoldOblique"}[style]
	case flags&serif != 0:
		return []string{"Times-Roman", "Times-Bold", "Times-Italic", "Times-BoldItalic"}[style]
	}
	return []string{"Helvetica", "Helvetica-Bold", "Helvetica-Oblique", "Helvetica-BoldOblique"}[style]
}

// formEncoding returns nil for one that isn't the same in every file.
func (w *writer) formEncoding(old types.Dict) (types.Dict, error) {
	base, _ := old["BaseEncoding"].(types.Name)
	list, err := lenient[types.Array](w.file, old["Differences"])
	if err != nil {
		return nil, err
	}
	code := 0
	for _, entry := range list {
		switch entry := entry.(type) {
		case types.Integer:
			code = int(entry)
		case types.Name:
			if !removal.IsUsual(code, string(entry)) {
				return nil, nil
			}
			code++
		default:
			return nil, nil
		}
	}
	made := types.Dict{"Type": types.Name("Encoding")}
	if len(list) > 0 {
		made["Differences"] = slices.Clone(list)
	}
	if slices.Contains([]types.Name{"WinAnsiEncoding", "MacRomanEncoding", "StandardEncoding"}, base) {
		made["BaseEncoding"] = base
	}
	return made, nil
}

// same follows references in the second one.
func (w *writer) same(a, b types.Object, depth int) bool {
	b, err := w.Dereference(b)
	if err != nil || depth > maxDepth {
		return false
	}
	switch a := a.(type) {
	case types.Dict:
		b, ok := b.(types.Dict)
		if !ok || len(a) != len(b) {
			return false
		}
		for key, value := range a {
			if !w.same(value, b[key], depth+1) {
				return false
			}
		}
		return true
	case types.Array:
		b, ok := b.(types.Array)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !w.same(a[i], b[i], depth+1) {
				return false
			}
		}
		return true
	}
	return a == b
}
