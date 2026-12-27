package pdftest

import "fmt"

// Threads has one page with a comment thread as Acrobat writes it, and with replies that lead nowhere. The entries of
// its annotation list are named in the order of ThreadNames.
func Threads() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots), text("F1", 12, 60, 700, "A sentence that somebody commented on."))
	page := d.kids[0]
	common := "/M(D:20260203040506Z)/CreationDate(D:20260203040506Z)"
	red := d.stream("/Type/XObject/Subtype/Form/BBox[0 0 40 40]/Resources<<>>", "1 0 0 rg 0 0 40 40 re f")
	numbers := make([]int, len(ThreadNames))
	for i := range numbers {
		numbers[i] = d.reserve()
	}
	note := func(i int, parent, entries string) {
		d.set(numbers[i], "<</Type/Annot/Subtype/Text/P %d 0 R/NM(%s)/Rect[300 600 340 640]/AP<</N %d 0 R>>%s%s%s>>",
			page, ThreadNames[i], red, parent, common, entries)
	}
	to := func(i int) string { return fmt.Sprintf("/IRT %d 0 R", numbers[i]) }
	d.set(numbers[0], "<</Type/Annot/Subtype/Highlight/P %d 0 R/NM(%s)/Rect[58 696 300 714]/QuadPoints[58 714 300 714 58 696 300 696]"+
		"/C[1 0.85 0.2]/T(Eve)/Contents(Is this right?)/Popup %d 0 R/F 4%s>>", page, ThreadNames[0], numbers[1], common)
	d.set(numbers[1], "<</Type/Annot/Subtype/Popup/P %d 0 R/Rect[430 600 580 710]/Parent %d 0 R/Open false>>", page, numbers[0])
	note(2, to(0), "/RT/R/T(Ada)/Contents(I agree)/F 28")
	note(3, to(0), "/RT/R/T(Eve)/Contents(Accepted set by Eve)/State(Accepted)/StateModel(Review)/F 30")
	// Okular and Poppler leave out RT, which means a reply.
	note(4, to(2), "/T(Eve)/Contents(Thanks)/F 4")
	d.set(numbers[5], "<</Type/Annot/Subtype/Square/P %d 0 R/NM(%s)/Rect[58 500 120 560]/C[0 0.3 0.8]/IRT %d 0 R/RT/Group/F 4%s>>",
		page, ThreadNames[5], numbers[0], common)
	note(6, to(7), "/Contents(Loop, one)/F 4")
	note(7, to(6), "/Contents(Loop, two)/F 4")
	note(8, to(1), "/Contents(Answers a popup)/F 4")
	note(9, "/IRT 999 0 R", "/Contents(Answers nothing)/F 4")
	list := ""
	for _, number := range numbers {
		list += fmt.Sprintf("%d 0 R ", number)
	}
	d.set(annots, "[%s]", list)
	return d.finish("")
}

var ThreadNames = []string{"root", "popup", "reply", "state", "nested", "group", "loop-1", "loop-2", "to-popup", "to-nothing"}

// DirectComment has a comment that stands in the annotation list itself, which nothing can refer to.
func DirectComment() []byte {
	d := newDocument()
	d.page(595, 842, "/Annots[<</Type/Annot/Subtype/Text/NM(direct)/Rect[60 600 80 620]/Contents(In the list)/F 4>>]",
		text("F1", 12, 60, 700, "One comment."))
	return d.finish("")
}

// Review has a highlighted sentence with a long thread and a status, and a note with one reply.
func Review() []byte {
	d := newDocument()
	annots := d.reserve()
	d.page(595, 842, fmt.Sprintf("/Annots %d 0 R", annots),
		text("F2", 20, 60, 760, "Heating outage in Block C")+text("F1", 12, 60, 700, "The boiler stopped at 02:40 on Saturday."))
	page := d.kids[0]
	var list []int
	add := func(entries, author, comment, day string) int {
		number := d.add("<</Type/Annot/P %d 0 R/T(%s)/Contents(%s)/CreationDate(D:202612%sZ)/M(D:202612%[4]sZ)%s>>",
			page, author, comment, day, entries)
		list = append(list, number)
		return number
	}
	highlight := add("/Subtype/Highlight/Rect[58 696 230 714]/QuadPoints[58 714 230 714 58 696 230 696]/C[1 0.85 0.2]/F 4",
		"Eve", "The log says 02:10. Which one is right?", "21091400")
	reply := fmt.Sprintf("/Subtype/Text/Rect[58 694 78 714]/IRT %d 0 R/RT/R/F 28", highlight)
	add(reply, "Sam", "02:10 is the first warning. It stopped at 02:40.", "21110200")
	add(reply, "Alex", "I added the warning to the timeline on page 2.", "21143000")
	add(reply+"/State(Accepted)/StateModel(Review)", "Eve", "Accepted set by Eve", "22080000")
	add(reply, "Eve", "Good, that settles it.", "22080500")
	note := add("/Subtype/Text/Rect[400 600 420 620]/C[0.3 0.55 1]/F 4", "Alex",
		"Ask the supplier for the service record before we send this.", "22102000")
	add(fmt.Sprintf("/Subtype/Text/Rect[400 600 420 620]/IRT %d 0 R/RT/R/F 28", note), "Sam", "Requested. They answer in January.", "22110000")
	refs := ""
	for _, number := range list {
		refs += fmt.Sprintf("%d 0 R ", number)
	}
	d.set(annots, "[%s]", refs)
	return d.finish("")
}
