// Package engine draws and reads PDF files with PDFium compiled to WebAssembly. Workers are PDFium instances, which
// read a Source through its reader, so the file is never copied into them.
package engine

import (
	"context"
	"io"
)

type Priority int

const (
	Interactive Priority = iota
	Prefetch
	// Background runs on a worker slot of its own and never holds up the other two.
	Background
	// Idle waits behind all other work on the background slot.
	Idle
)

// Engine is safe for concurrent use.
type Engine interface {
	// With runs fn on a worker that has src open. ctx only ends the waiting, not a running call. The Doc is valid until
	// fn returns. A call past its time limit makes With return a TIMEOUT error while fn may still be stuck in it, so fn
	// must not write to anything the caller reads after an error.
	With(ctx context.Context, src *Source, prio Priority, fn func(Doc) error) error
	Assemble(ctx context.Context, plan Assembly, w io.Writer) error
	// Print writes what a printer gets of src: annotations and filled fields become part of the pages, and the result
	// has no protection.
	Print(ctx context.Context, src *Source, sheet Sheet, w io.Writer) error
	// While the window is hidden, idle workers are kept for a second only.
	Trim(hidden bool)
	Forget(src *Source)
	Close() error
}

// Pages are addressed by their index in the source.
type Doc interface {
	// Pages has only sizes. Reading a crop box or rotation means parsing the page, which takes seconds for a long
	// document, so those are only in Box.
	Pages() ([]PageBox, error)
	Box(page int) (PageBox, error)
	// Render draws rows of BGRx from the top down, Width*4 bytes each. The fourth byte is undefined.
	Render(r RenderRequest, dst []byte) error
	Info() (DocInfo, error)
	Outline() ([]OutlineItem, error)
	Links(page int) ([]Link, error)
	Annots(page int) ([]RawAnnot, error)
	Text(page int) (PageText, error)
}

type PageBox struct {
	Width, Height float64    // as displayed, crop box and rotation applied
	Crop          [4]float64 // left, bottom, right, top in PDF user space; only from Doc.Box
	Rotation      int        // quarter turns clockwise the file asks for; only from Doc.Box
}

type RenderRequest struct {
	Page                int
	Rotation            int // quarter turns clockwise, added to those of the file
	Hide                []int
	States              []ButtonState // of checkboxes and radio buttons that differ from the file
	Layer               []byte        // one-page PDF drawn on top, nil for none
	Bare                bool          // without any annotation, also not the layer
	W, H                int           // the whole page in pixels, after Rotation
	X, Y, Width, Height int
}

// ButtonState names the look that the file has for a state. Empty is off.
type ButtonState struct {
	Index int
	State string
}

type Assembly struct {
	Base  *Source
	Pages []AssemblyPage
	// Without it the file is protected like Base.
	RemoveSecurity bool
}

// Rotation is in quarter turns, added to the page's own.
type AssemblyPage struct {
	Source          *Source
	Index, Rotation int
}

// Sheet is what goes on the paper.
type Sheet struct {
	Pages    []int   // indexes in the order they are printed, repeated ones allowed; -1 leaves a place empty
	Scale    float64 // of each page around its middle, the page size stays; 0 is 1
	PerSheet int     // 0, 1, 2, 4, 6, 9 or 16
	// Layout is the order of the places on a sheet: "lrtb" goes left to right and then down, "tblr" top to bottom
	// and then right, and so on. Empty is "lrtb".
	Layout string
	// Paper is width and height in points, turned for 2 and 6 on a sheet. Without it the paper has the size of the
	// first page. Only used with PerSheet above 1.
	Paper [2]float64
	Omit  map[int][]int // annotations that aren't printed, by their place in a page's list
}
