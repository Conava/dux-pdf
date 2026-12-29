package doc

// Touch is where an operation changed something: an annotation or an area, or else the whole page.
type Touch struct {
	Page  string
	Annot string      // the id of an annotation or of a place of a field
	Area  *[4]float64 // in user space
}

// Touched is where op makes two states differ, whichever of them is from before it. All pages it lists are in now.
func Touched(op Operation, before, now *State) []Touch {
	var places []Touch
	switch op := op.(type) {
	case *AnnotAdd:
		for i := range op.Annots {
			places = append(places, Touch{Page: op.Annots[i].Page, Annot: op.Annots[i].ID})
		}
	case *AnnotUpdate:
		places = []Touch{{Page: op.Page, Annot: op.Annot.ID}}
	case *AnnotDelete:
		for _, ref := range op.Annots {
			if !ref.Along {
				places = append(places, Touch{Page: ref.Page, Annot: ref.ID})
			}
		}
	case *FormFill:
		for i := range op.Fields {
			for _, p := range op.Fields[i].Places {
				if !p.Hidden {
					places = append(places, Touch{Page: p.Page, Annot: fileAnnotID(p.Page, p.Index)})
				}
			}
		}
	case *RedactApply:
		for i := range op.Pages {
			for _, area := range op.Pages[i].Areas {
				places = append(places, Touch{Page: op.Pages[i].Page, Area: &area})
			}
		}
	case *PagesRotate:
		return now.inOrder(op.Pages)
	case *PagesMove:
		return now.inOrder(op.Pages)
	case *PagesDelete, *PagesInsert:
		return cameOrWent(before, now)
	}
	return places
}

func (s *State) inOrder(ids []string) []Touch {
	listed := make(map[string]bool, len(ids))
	for _, id := range ids {
		listed[id] = true
	}
	var places []Touch
	for _, page := range s.Pages {
		if listed[page.ID] {
			places = append(places, Touch{Page: page.ID})
		}
	}
	return places
}

// cameOrWent has the pages that are new. Where pages went, it has the one that follows now and the one before.
func cameOrWent(before, now *State) []Touch {
	ids := func(s *State) map[string]bool {
		all := make(map[string]bool, len(s.Pages))
		for _, page := range s.Pages {
			all[page.ID] = true
		}
		return all
	}
	had, has := ids(before), ids(now)
	var places []Touch
	for _, page := range now.Pages {
		if !had[page.ID] {
			places = append(places, Touch{Page: page.ID})
		}
	}
	last, gap := "", false
	around := func(next string) {
		for _, id := range []string{next, last} {
			if gap && id != "" {
				places = append(places, Touch{Page: id})
			}
		}
	}
	for _, page := range before.Pages {
		if !has[page.ID] {
			gap = true
			continue
		}
		around(page.ID)
		last, gap = page.ID, false
	}
	around("")
	return places
}

// Rects finds the place of an annotation or a field by its id, in user space. A reply is shown with its comment, so it
// has the place of that.
func (p *Page) Rects(originals []FileAnnot) func(id string) (rect [4]float64, ok bool) {
	list := p.Annots(originals)
	annots := make(map[string]*Annot, len(list))
	for i := range list {
		annots[list[i].ID] = &list[i]
	}
	return func(id string) (rect [4]float64, ok bool) {
		annot := annots[id]
		if annot == nil {
			// Fields aren't listed. They stay where the file has them.
			_, index, fromFile := splitFileAnnotID(id)
			if !fromFile || index >= len(originals) || originals[index].Shape != ShapeOfField || p.isDeleted(index) {
				return rect, false
			}
			return originals[index].Rect, true
		}
		for range maxChain {
			comment := annots[annot.Parent]
			if comment == nil {
				break
			}
			annot = comment
		}
		return annot.Rect, true
	}
}
