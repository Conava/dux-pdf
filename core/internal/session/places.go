package session

import "github.com/Conava/dux-pdf/core/internal/doc"

// Place is where an undo or redo changed something. Without a rect that is the whole page.
type Place struct {
	Page string      `json:"page"`
	Rect *[4]float64 `json:"rect,omitempty"` // x, y, width, height
}

// places are where op changed the document, the first being the one to show. An annotation that moved comes with both
// rects, that of now first. A page that isn't in memory comes without a rect, since reading it could take long.
func (s *Session) places(op doc.Operation, before, now *doc.State) []Place {
	places := []Place{}
	pages := map[string]func(doc.Touch) [][4]float64{}
	pagesNow, pagesBefore := byID(now), byID(before)
	for _, touch := range doc.Touched(op, before, now) {
		if touch.Annot == "" && touch.Area == nil {
			places = append(places, Place{Page: touch.Page})
			continue
		}
		rects, known := pages[touch.Page]
		if !known {
			rects = s.rectsOn(pagesNow[touch.Page], pagesBefore[touch.Page])
			pages[touch.Page] = rects
			if rects == nil {
				places = append(places, Place{Page: touch.Page})
			}
		}
		if rects == nil {
			continue
		}
		for _, rect := range rects(touch) {
			places = append(places, Place{touch.Page, &rect})
		}
	}
	return places
}

func byID(state *doc.State) map[string]*doc.Page {
	pages := make(map[string]*doc.Page, len(state.Pages))
	for _, page := range state.Pages {
		pages[page.ID] = page
	}
	return pages
}

// rectsOn is nil for a page that isn't in memory. was is the page before the step.
func (s *Session) rectsOn(page, was *doc.Page) func(doc.Touch) [][4]float64 {
	if page == nil || was == nil {
		return nil
	}
	file := s.knownPage(page)
	if file == nil {
		return nil
	}
	geometry := page.Geometry(file.box.Crop, file.box.Rotation)
	states := []func(string) ([4]float64, bool){page.Rects(file.annots), was.Rects(file.annots)}
	return func(touch doc.Touch) (rects [][4]float64) {
		if touch.Area != nil {
			return [][4]float64{geometry.RectToPage(*touch.Area)}
		}
		for _, find := range states {
			rect, there := find(touch.Annot)
			if rect = geometry.RectToPage(rect); there && (len(rects) == 0 || rects[0] != rect) {
				rects = append(rects, rect)
			}
		}
		return rects
	}
}
