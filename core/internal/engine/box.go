package engine

import (
	"math"
	"slices"
	"strings"
)

// PaddingKey has the space between the text and the border of our text boxes whose line bends or has an ending, or
// that are cloudy. What their drawing looks like can't be read back, so the rest comes from the entries.
const PaddingKey = "DuxPDFPadding"

// KneeKey has the point where the line of a callout bends, as TipKey has its tip.
const KneeKey = "DuxPDFKnee"

// BoxEntries is what the dictionary of a text box says that PDFium can't read, in PDF user space.
type BoxEntries struct {
	Rect, Insets [4]float64 // the insets are /RD
	Drawn        bool       // it has an appearance
	Line         []float64  // /CL with two or three points, nil for one that can't be used
	Ending       string     // /LE at the tip, "" for none
	EndingFill   string     // /IC
	Fill         string     // /C
	Width        float64    // of the border
	Dash         []float64
	Radius       float64
	Cloud        float64 // intensity of a cloudy border, 0 for another one
}

// Dashes is nil for lengths that make no pattern.
func Dashes(lengths []float64) []float64 {
	if len(lengths) == 0 {
		return nil
	}
	return dashes(lengths, 1)
}

// ApplyBoxEntries completes a text box for which NeedsEntries is set.
func ApplyBoxEntries(a *RawAnnot, e *BoxEntries) {
	// Our straight callouts have their tip in TipKey. /CL may be stale where another app moved only /Rect.
	if a.Own && a.OwnPadding == nil && len(e.Line) != 6 && e.Ending == "" && e.Cloud == 0 {
		return
	}
	a.Ending, a.EndingFill, a.Cloud = e.Ending, e.EndingFill, e.Cloud
	if a.OwnPadding != nil {
		a.Padding, a.Fill, a.Border, a.Dash, a.Radius = *a.OwnPadding, e.Fill, e.Width, e.Dash, e.Radius
		return
	}
	found := a.Tip != nil
	line := e.Line
	for i := 0; i+1 < len(line); i += 2 {
		if !(distance([2]float64{line[i], line[i+1]}, e.Rect) <= 1) {
			line = nil
		}
	}
	if line != nil {
		a.Tip = &[2]float64{line[0], line[1]}
		if len(line) == 6 {
			a.Knee = &[2]float64{line[2], line[3]}
		}
		if a.Line == nil {
			a.Line = line
		}
	} else if found && len(a.Line) == 6 {
		// without a /CL that fits, the drawing says where it bends
		a.Knee = &[2]float64{a.Line[2], a.Line[3]}
	}
	// Without a line there is no ending.
	if !found && line == nil {
		a.Ending, a.EndingFill = "", ""
	}
	// The drawing of a cloud is no frame, and without a drawing there is none.
	if e.Cloud == 0 && (line == nil || found && e.Drawn) {
		return
	}
	box := inner(e.Rect, e.Insets)
	a.Fill, a.Border, a.Dash, a.Radius = e.Fill, min(e.Width, shorter(box)/2), e.Dash, e.Radius
	a.Padding = fittingPadding(box, a)
	edge := a.Padding + a.Border/2
	a.Rect = inner(box, [4]float64{edge, edge, edge, edge})
}

// fittingPadding is for a box of another app, which can be tight. A line of text is about 1.4 times as high as its size.
func fittingPadding(box [4]float64, a *RawAnnot) float64 {
	lines := strings.Count(a.Text, "\n") + strings.Count(a.Text, "\r") + 1
	room := shorter(box)
	return min(max((room-a.Border-1.4*a.FontSize*float64(lines))/2, minPadding), textBoxPadding)
}

// UsableLine is nil unless a /CL has two or three points near enough to matter.
func UsableLine(line []float64) []float64 {
	if len(line) != 4 && len(line) != 6 || slices.ContainsFunc(line, func(n float64) bool { return !(math.Abs(n) <= farthestTip) }) {
		return nil
	}
	return line
}
