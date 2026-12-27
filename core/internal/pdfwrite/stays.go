package pdfwrite

import (
	"context"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Extras are parts of a file that redacting its pages leaves as they are.
type Extras struct {
	Attachments  int
	HiddenLayers bool // there are layers that a reader doesn't show at first
}

// FindExtras counts attachments of the file and of its pages.
func FindExtras(ctx context.Context, data source, password string) (Extras, error) {
	return alone(ctx, func(ctx context.Context) (found Extras, err error) {
		f, err := read(ctx, data, password, model.LISTINFO)
		if err != nil {
			return found, err
		}
		g := newGuide(f)
		// Of a damaged list it has what can be read.
		g.read(func() {
			catalog := g.catalog()
			names, _ := g.at(catalog["Names"]).(types.Dict)
			g.tree(names["EmbeddedFiles"], "Names", func(_, _ types.Object) { found.Attachments++ })
			layers, _ := g.at(catalog["OCProperties"]).(types.Dict)
			config, _ := g.at(layers["D"]).(types.Dict)
			found.HiddenLayers = len(g.list(config["OFF"])) > 0 || startsHidden(config) && len(g.list(layers["OCGs"])) > 0
		})
		for page := range f.pages {
			_, list, err := f.annots(page)
			if err != nil {
				return found, err
			}
			for _, o := range list {
				annot, err := f.annotation(o)
				if err != nil {
					return found, err
				}
				if annot["Subtype"] == types.Name("FileAttachment") {
					found.Attachments++
				}
			}
		}
		return found, nil
	})
}
