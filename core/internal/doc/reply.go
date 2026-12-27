package doc

import "strings"

// maxChain is how many answers to answers are followed. A longer chain, or a loop, makes its end a comment of its own.
const maxChain = 100

// IsReply says that the annotation answers another one. It is listed with that one and isn't drawn.
func (a *Annot) IsReply() bool { return a.Parent != "" }

// threadParent is the index of the annotation that the one at index answers, -1 when it is no reply. Another kind than
// a note, or a note that is grouped with what it refers to, is drawn like any other annotation.
func threadParent(annots []FileAnnot, index int) int {
	a := &annots[index]
	if a.Kind != Note || a.Group {
		return -1
	}
	at := index
	for range maxChain + 1 {
		next := annots[at].Parent
		if next < 0 || next >= len(annots) || annots[next].Kind == "" {
			if at == index {
				return -1
			}
			return a.Parent
		}
		// Anything that isn't a reply itself ends the chain.
		if annots[next].Kind != Note || annots[next].Group {
			return a.Parent
		}
		at = next
	}
	return -1
}

// Replies are the indexes in the source of the replies of the file, which aren't drawn.
func (p *Page) Replies(originals []FileAnnot) []int {
	var replies []int
	for index := range originals {
		if annot, ok := p.fileAnnot(originals, index); ok && annot.IsReply() {
			replies = append(replies, index)
		}
	}
	return replies
}

// addedReplies lists what was added here to answer a listed annotation, and what answers that.
func (d *deletion) addedReplies(page *Page) {
	for more := true; more; {
		more = false
		for i := range page.Added {
			a := &page.Added[i]
			if _, gone := d.listed[a.Parent]; gone && a.IsReply() && d.list(page, a.ID, true) {
				more = true
			}
		}
	}
}

// newReply is a reply to the annotation parent on the page. It is where that one is, since it isn't shown itself.
func newReply(env Env, pageID, parent string) (Annot, error) {
	page, answered, _, err := env.annot(parent)
	if err != nil {
		return Annot{}, err
	}
	if page.ID != pageID {
		return Annot{}, newError(CodeInvalid, "a reply is on the page of what it answers")
	}
	reply := Annot{Kind: Note, Parent: parent, Color: answered.Color, Rect: answered.Rect}
	if !isColor(reply.Color) {
		reply.Color = defaultReplyColor
	}
	// Some apps have annotations without an area.
	reply.Rect[2] = max(reply.Rect[2], reply.Rect[0]+1)
	reply.Rect[3] = max(reply.Rect[3], reply.Rect[1]+1)
	return reply, nil
}

const defaultReplyColor = "#ffd54a"

// replyTo is the copy of parent on a copy of a page: ids has those of the added annotations.
func replyTo(parent, from, to string, ids map[string]string) string {
	if id, ok := ids[parent]; ok {
		return id
	}
	if page, index, fromFile := splitFileAnnotID(parent); fromFile && page == from {
		return fileAnnotID(to, index)
	}
	return parent
}

func isBlankReply(a *Annot) bool { return a.IsReply() && strings.TrimSpace(a.Text) == "" }

// FileIndex is the place in the source page that the id of an annotation of the file names.
func FileIndex(id string) (index int, ok bool) {
	_, index, ok = splitFileAnnotID(id)
	return index, ok
}

// OnlyReplyTo reports whether op adds nothing but one reply to parent.
func (op *AnnotAdd) OnlyReplyTo(parent string) bool {
	return len(op.Annots) == 1 && op.Annots[0].Parent == parent
}
