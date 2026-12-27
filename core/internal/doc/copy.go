package doc

import (
	"crypto/rand"
	"slices"
)

type pageLook struct {
	ID  string `json:"id"`
	Rev int    `json:"rev"`
}

// copyOfPages puts a page that was cut back as the same page, so what leads to it still does. Everything else gets ids
// of its own.
func copyOfPages(env Env, after string, looks []pageLook) (Operation, error) {
	if len(looks) == 0 || len(looks) > maxListed {
		return nil, newError(CodeInvalid, "%d pages to copy", len(looks))
	}
	used := make(map[string]bool, len(env.State.Pages))
	for _, page := range env.State.Pages {
		used[page.ID] = true
	}
	op := &PagesInsert{After: after, Origin: Origin{Kind: KindPages}}
	for _, look := range looks {
		page := env.Copied(look.ID, look.Rev)
		if page == nil {
			return nil, newError(CodeNotFound, "page %q isn't there any more", look.ID)
		}
		inserted := InsertedPage{
			ID: page.ID, SourcePage: SourcePage{Index: page.Index, Box: page.Box}, Source: page.Source,
			Rotation: page.Rotation, Added: page.Added, Changed: page.Changed, Deleted: page.Deleted,
			Redacted: page.Redacted,
		}
		if used[page.ID] {
			inserted.ID = newID("p")
			inserted.Added, inserted.Changed = copiedAnnots(page, inserted.ID)
		}
		used[inserted.ID] = true
		op.Pages = append(op.Pages, inserted)
	}
	env.agree(op)
	return op, nil
}

func copiedAnnots(page *Page, id string) (added []Annot, changed []Override) {
	added = slices.Clone(page.Added)
	ids := make(map[string]string, len(added))
	for i := range added {
		ids[added[i].ID] = newID("a")
		added[i].ID = ids[added[i].ID]
		added[i].NM = NamePrefix + rand.Text()
	}
	// Threads stay on the copy.
	for i := range added {
		added[i].Parent = replyTo(added[i].Parent, page.ID, id, ids)
	}
	changed = slices.Clone(page.Changed)
	for i := range changed {
		changed[i].Annot.ID = fileAnnotID(id, changed[i].Index)
		changed[i].Annot.Parent = replyTo(changed[i].Annot.Parent, page.ID, id, ids)
	}
	return added, changed
}
