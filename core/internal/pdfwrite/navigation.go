package pdfwrite

import (
	"cmp"
	"maps"
	"math"
	"slices"

	"github.com/duxlabs-dev/dux-go/log"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

// Entry is a line of a table of contents. Page is the place in the document that it leads to.
type Entry struct{ Level, Page int }

const (
	NoPage = -1 // it leads to none, or out of the document
	Gone   = -2 // its page isn't in the document any more
)

// Line says which entry stands in a line: one of the document for File 0, or of the inserted file with that number.
type Line struct{ File, Index int }

// Contents puts the entries of inserted files between those of the document. Of the document those go whose page is gone,
// unless one below them stays. Of a file only those come along that lead to a page here, with the ones above them. An
// entry at the top, with all below it, stands before the first one that leads further back.
func Contents(own []Entry, inserted ...[]Entry) []Line {
	stays := staying(own, func(e Entry) bool { return e.Page != Gone })
	chapters := split(0, own, stays)
	left := engine.MaxOutline - len(stays)
	for i, entries := range inserted {
		stays := staying(entries, func(e Entry) bool { return e.Page >= 0 && e.Level < engine.MaxOutlineLevel })
		stays = stays[:min(len(stays), max(left, 0))]
		left -= len(stays)
		if len(stays) == 0 {
			continue
		}
		var merged []chapter
		for _, added := range split(i+1, entries, stays) {
			for len(chapters) > 0 && chapters[0].page <= added.page {
				merged = append(merged, chapters[0])
				chapters = chapters[1:]
			}
			merged = append(merged, added)
		}
		chapters = append(merged, chapters...)
	}
	var lines []Line
	for _, s := range chapters {
		lines = append(lines, s.lines...)
	}
	return lines
}

// chapter is an entry at the top with all below it. page is the first one that any of them leads to.
type chapter struct {
	lines []Line
	page  int
}

func split(file int, entries []Entry, indexes []int) (chapters []chapter) {
	for _, i := range indexes {
		if entries[i].Level == 0 {
			chapters = append(chapters, chapter{page: NoPage})
		}
		last := &chapters[len(chapters)-1]
		last.lines = append(last.lines, Line{file, i})
		if last.page < 0 {
			last.page = entries[i].Page
		}
	}
	return chapters
}

func staying(entries []Entry, stays func(Entry) bool) (indexes []int) {
	below := -1 // the level of the entry that follows among those that stay
	for i, entry := range slices.Backward(entries) {
		if below > entry.Level || stays(entry) {
			indexes = append(indexes, i)
			below = entry.Level
		}
	}
	slices.Reverse(indexes)
	return indexes
}

// guide reads how to find a way through a file: labels of pages, names of targets and the table of contents. None of
// that may keep a document from being saved, so what can't be read is left out, and shows only in damaged.
type guide struct {
	*file
	left    int // like that of the file, which keeps its own for what it can't be saved without
	damaged bool
	numbers map[int]int // indexes of pages by object number
	named   map[string]destination
	order   []string // of the names in their tree
}

type destination struct {
	key, target types.Object
}

func newGuide(f *file) *guide {
	g := &guide{file: f, left: fewElements + int(f.data.Size()/4), numbers: map[int]int{}}
	for i, ref := range slices.Backward(f.pages) {
		g.numbers[ref.ObjectNumber.Value()] = i
	}
	return g
}

// read says whether do could read everything.
func (g *guide) read(do func()) (sound bool) {
	g.damaged = false
	g.file.left, g.left = g.left, g.file.left
	defer func() {
		g.file.left, g.left = g.left, g.file.left
		// pdfcpu panics on some damaged files.
		if r := recover(); r != nil {
			log.Warnf("reading labels, names or contents failed: %v", r)
			sound = false
		}
	}()
	do()
	return !g.damaged
}

func (g *guide) at(o types.Object) types.Object {
	found, err := g.Dereference(o)
	if err != nil || g.file.left < 0 {
		g.damaged = true
		return nil
	}
	return found
}

func expect[T types.Object](g *guide, o types.Object) T {
	found := g.at(o)
	typed, ok := found.(T)
	g.damaged = g.damaged || found != nil && !ok
	return typed
}

// list counts what it returns each time, since objects may share a list.
func (g *guide) list(o types.Object) types.Array {
	list := expect[types.Array](g, o)
	if g.spend(len(list)) != nil {
		g.damaged = true
		return nil
	}
	return list
}

// tree calls each for the keys and values in a tree of numbers or names, whose leaves have them in the entry of that
// name. Nothing is lost when it leads back into itself.
func (g *guide) tree(root types.Object, leaves string, each func(key, value types.Object)) {
	seen := map[int]bool{}
	var walk func(o types.Object, depth int)
	walk = func(o types.Object, depth int) {
		if ref, ok := o.(types.IndirectRef); ok {
			if seen[ref.ObjectNumber.Value()] {
				return
			}
			seen[ref.ObjectNumber.Value()] = true
		}
		if depth > maxDepth {
			g.damaged = true
			return
		}
		node := expect[types.Dict](g, o)
		pairs := g.list(node[leaves])
		g.damaged = g.damaged || len(pairs)%2 != 0
		for i := 0; i+1 < len(pairs); i += 2 {
			each(g.at(pairs[i]), pairs[i+1])
		}
		for _, kid := range g.list(node["Kids"]) {
			walk(kid, depth+1)
		}
	}
	walk(root, 0)
}

func (g *guide) catalog() types.Dict {
	catalog, err := g.Catalog()
	g.damaged = g.damaged || err != nil
	return catalog
}

func unescaped(o types.Object) (string, bool) {
	var raw []byte
	var err error
	switch o := o.(type) {
	case types.StringLiteral:
		raw, err = types.Unescape(o.Value())
	case types.HexLiteral:
		raw, err = o.Bytes()
	default:
		return "", false
	}
	return string(raw), err == nil
}

func (g *guide) names() {
	if g.named != nil {
		return
	}
	g.named = map[string]destination{}
	catalog := g.catalog()
	add := func(name string, d destination) {
		if _, known := g.named[name]; !known {
			g.named[name] = d
			g.order = append(g.order, name)
		}
	}
	g.tree(expect[types.Dict](g, catalog["Names"])["Dests"], "Names", func(key, target types.Object) {
		name, ok := unescaped(key)
		if !ok {
			g.damaged = true
			return
		}
		add(name, destination{key, target})
	})
	old := expect[types.Dict](g, catalog["Dests"])
	for key, target := range old {
		if name, err := types.DecodeName(key); err == nil {
			if _, known := g.named[name]; !known {
				g.named[name] = destination{target: target}
			}
		}
	}
}

// target returns the index of the page that a destination leads to, and what to show of it.
func (g *guide) target(o types.Object) (page int, view types.Array) {
	o = g.at(o)
	name, ok := unescaped(o)
	if old, isName := o.(types.Name); isName {
		decoded, err := types.DecodeName(old.Value())
		name, ok = decoded, err == nil
	}
	if ok {
		g.names()
		o = g.at(g.named[name].target)
	}
	return g.explicit(o)
}

func (g *guide) explicit(o types.Object) (page int, view types.Array) {
	o = g.at(o)
	if d, ok := o.(types.Dict); ok {
		o = g.at(d["D"])
	}
	list, _ := o.(types.Array)
	if len(list) == 0 {
		return NoPage, nil
	}
	const longest = 5 // a kind and four numbers
	for _, part := range list[1:min(len(list), 1+longest)] {
		part = g.at(part)
		switch part.(type) {
		case types.Name, types.Integer, types.Float:
		default:
			part = nil
		}
		// Targets may share a long name.
		if g.spend(elements(part, 0)) != nil {
			g.damaged = true
			return NoPage, nil
		}
		view = append(view, part)
	}
	switch first := list[0].(type) {
	case types.IndirectRef:
		if page, ok := g.numbers[first.ObjectNumber.Value()]; ok {
			return page, view
		}
	case types.Integer:
		if first >= 0 && first.Value() < len(g.pages) {
			return first.Value(), view
		}
	}
	return NoPage, nil
}

// link returns the index of the page that an entry of the contents leads to. Its action counts before its target.
func (g *guide) link(d types.Dict) (page int, view types.Array) {
	if action, ok := g.at(d["A"]).(types.Dict); ok {
		if g.at(action["S"]) != types.Name("GoTo") {
			return NoPage, nil
		}
		return g.target(action["D"])
	}
	return g.target(d["Dest"])
}

type label struct {
	style  types.Name
	prefix types.Object
	number int
}

func (l label) follows(before label) bool {
	return l.style == before.style && l.prefix == before.prefix && (l.style == "" || l.number == before.number+1)
}

func (l label) dict() types.Dict {
	d := types.Dict{}
	if l.prefix != nil {
		d["P"] = l.prefix
	}
	if l.style != "" {
		d["S"] = l.style
		if l.number != 1 {
			d["St"] = types.Integer(l.number)
		}
	}
	return d
}

// labels are those from a page on, until the next one.
type labels struct {
	label
	from int
}

func (g *guide) labels() (list []labels) {
	g.tree(g.catalog()["PageLabels"], "Nums", func(key, value types.Object) {
		from, ok := key.(types.Integer)
		d := expect[types.Dict](g, value)
		if !ok || from < 0 || d == nil {
			g.damaged = true
			return
		}
		l := labels{label{number: 1}, from.Value()}
		l.style = expect[types.Name](g, d["S"])
		if first := expect[types.Integer](g, d["St"]); first > 0 {
			l.number = min(first.Value(), math.MaxInt32)
		}
		switch prefix := g.at(d["P"]).(type) {
		case types.StringLiteral, types.HexLiteral:
			l.prefix = prefix
		}
		// Ranges may share a long prefix or style.
		if g.spend(elements(l.prefix, 0)+elements(l.style, 0)) != nil {
			g.damaged = true
			return
		}
		list = append(list, l)
	})
	slices.SortStableFunc(list, func(a, b labels) int { return cmp.Compare(a.from, b.from) })
	return list
}

func labelOf(list []labels, page int) (label, bool) {
	next, _ := slices.BinarySearchFunc(list, page+1, func(l labels, page int) int { return cmp.Compare(l.from, page) })
	if next == 0 {
		return label{}, false
	}
	found := list[next-1]
	found.number += page - found.from
	return found.label, true
}

// item is an entry of the contents. ref is empty as long as it isn't in the file.
type item struct {
	Entry
	ref  types.IndirectRef
	dict types.Dict
	view types.Array
}

func (i item) open() bool { count := i.dict.IntEntry("Count"); return count != nil && *count > 0 }

func (g *guide) contents() (list []item) {
	root := g.catalog()["Outlines"]
	holder := expect[types.Dict](g, root)
	if kind := holder.Type(); kind != nil && *kind != "Outlines" {
		g.damaged = true
		return nil
	}
	seen := map[int]bool{}
	if ref, ok := root.(types.IndirectRef); ok {
		seen[ref.ObjectNumber.Value()] = true
	}
	var walk func(next types.Object, level int)
	walk = func(next types.Object, level int) {
		for next != nil {
			ref, ok := next.(types.IndirectRef)
			number := ref.ObjectNumber.Value()
			if seen[number] {
				return
			}
			if _, isPage := g.numbers[number]; !ok || isPage || level > maxDepth {
				g.damaged = true
				return
			}
			seen[number] = true
			d := expect[types.Dict](g, ref)
			// Entries have no type. Something else must not be changed like one.
			if kind := d.Type(); d == nil || kind != nil && *kind != "Outlines" && *kind != "Outline" {
				g.damaged = g.damaged || d != nil
				return
			}
			page, view := g.link(d)
			list = append(list, item{Entry{level, page}, ref, d, view})
			walk(d["First"], level+1)
			next = d["Next"]
		}
	}
	walk(holder["First"], 0)
	return list
}

func entriesOf(items []item) []Entry {
	list := make([]Entry, len(items))
	for i := range items {
		list[i] = items[i].Entry
	}
	return list
}

// withoutTargets removes what only finds pages that go. The same page may be at two places, and has a label for each.
func (p *pruner) withoutTargets(kept []bool) error {
	g := newGuide(p.file)
	gone := func(page int) bool { return page >= 0 && !p.pages[p.writer.pages[page].ObjectNumber.Value()] }

	var ranges []labels
	if g.read(func() { ranges = g.labels() }) {
		if err := p.withoutLabels(ranges, kept); err != nil {
			return err
		}
	} else {
		log.Warnf("damaged page labels are left as they are")
	}

	var items []item
	if g.read(func() { items = g.contents() }) {
		for i := range items {
			if gone(items[i].Page) {
				items[i].Page = Gone
			}
		}
		lines := Contents(entriesOf(items))
		left := make([]item, len(lines))
		for i, line := range lines {
			left[i] = items[line.Index]
		}
		if len(left) < len(items) {
			if err := p.link(left); err != nil {
				return err
			}
		}
	} else {
		log.Warnf("a damaged table of contents is left as it is")
	}

	lost := map[string]bool{}
	sound := g.read(func() {
		g.named, g.order = nil, nil // damage may have shown when they were read for the contents
		g.names()
		for name, d := range g.named {
			if page, _ := g.explicit(d.target); gone(page) {
				lost[name] = true
			}
		}
	})
	switch {
	case !sound:
		log.Warnf("damaged names of targets are left as they are")
	case len(lost) > 0:
		if err := p.withoutNames(g, lost, gone); err != nil {
			return err
		}
	}
	return p.ctx.Err()
}

func (w *writer) withoutLabels(ranges []labels, kept []bool) error {
	last := len(kept)
	for last > 0 && !kept[last-1] {
		last--
	}
	left := make([]labels, 0, len(ranges))
	changed := false
	for i, l := range ranges {
		end := len(kept)
		if i+1 < len(ranges) {
			end = min(end, ranges[i+1].from)
		}
		if l.from < end && slices.Contains(kept[l.from:end], true) {
			left = append(left, l)
			continue
		}
		changed = true
		if l.from < last {
			left = append(left, labels{from: l.from})
		}
	}
	if !changed {
		return nil
	}
	return w.putLabels(left)
}

func (w *writer) putLabels(list []labels) error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	nums := make(types.Array, 0, 2*len(list))
	for _, l := range list {
		nums = append(nums, types.Integer(l.from), l.dict())
	}
	ref, err := w.add(types.Dict{"Nums": nums})
	if err != nil {
		return err
	}
	catalog["PageLabels"] = ref
	w.rewrite(*w.Root)
	return nil
}

func (w *writer) withoutNames(g *guide, lost map[string]bool, gone func(page int) bool) error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	old, err := w.DereferenceDict(catalog["Dests"])
	if err != nil {
		return err
	}
	// Such a name may be in the tree too, for another page, so its own target counts.
	maps.DeleteFunc(old, func(_ string, target types.Object) bool {
		page, _ := g.explicit(target)
		return gone(page)
	})
	w.rewriteEntry(catalog["Dests"])

	order := slices.DeleteFunc(slices.Clone(g.order), func(name string) bool { return lost[name] })
	if len(order) == len(g.order) {
		return nil
	}
	slices.Sort(order)
	const many = 100
	var kids types.Array
	for part := range slices.Chunk(order, many) {
		var pairs types.Array
		for _, name := range part {
			pairs = append(pairs, g.named[name].key, g.named[name].target)
		}
		limits := types.Array{pairs[0], pairs[len(pairs)-2]}
		ref, err := w.add(types.Dict{"Limits": limits, "Names": pairs})
		if err != nil {
			return err
		}
		kids = append(kids, ref)
	}
	names, err := w.DereferenceDict(catalog["Names"])
	if err != nil {
		return err
	}
	if delete(names, "Dests"); len(kids) > 0 {
		names["Dests"] = types.Dict{"Kids": kids}
	}
	w.rewriteEntry(catalog["Names"])
	return nil
}

// rewriteEntry is for the value of an entry in the catalog.
func (w *writer) rewriteEntry(o types.Object) {
	if ref, ok := o.(types.IndirectRef); ok {
		w.rewrite(ref)
	} else {
		w.rewrite(*w.Root)
	}
}

// link makes the items the whole table of contents, in this order.
func (w *writer) link(items []item) error {
	catalog, err := w.Catalog()
	if err != nil {
		return err
	}
	if len(items) == 0 {
		delete(catalog, "Outlines")
		w.rewrite(*w.Root)
		return nil
	}
	root, err := w.DereferenceDict(catalog["Outlines"])
	if err != nil {
		return err
	}
	holder, ok := catalog["Outlines"].(types.IndirectRef)
	if !ok {
		if root == nil {
			root = types.Dict{"Type": types.Name("Outlines")}
		}
		if holder, err = w.add(root); err != nil {
			return err
		}
		catalog["Outlines"] = holder
		w.rewrite(*w.Root)
	}
	type node struct {
		first, last, before, after, parent int
		visible                            int // entries below while this one is open
	}
	const none = -1
	nodes := make([]node, len(items)+1) // the last one is the root
	top := len(items)
	for i := range nodes {
		nodes[i] = node{none, none, none, none, none, 0}
	}
	var above []int
	for i := range items {
		for len(above) > 0 && items[above[len(above)-1]].Level >= items[i].Level {
			above = above[:len(above)-1]
		}
		parent := top
		if len(above) > 0 {
			parent = above[len(above)-1]
		}
		nodes[i].parent = parent
		if before := nodes[parent].last; before == none {
			nodes[parent].first = i
		} else {
			nodes[i].before, nodes[before].after = before, i
		}
		nodes[parent].last = i
		above = append(above, i)
	}
	put := func(d types.Dict, key string, value types.Object) bool {
		if d[key] == value {
			return false
		}
		if d[key] = value; value == nil {
			delete(d, key)
		}
		return true
	}
	reference := func(at int) types.Object {
		switch at {
		case none:
			return nil
		case top:
			return holder
		}
		return items[at].ref
	}
	links := func(d types.Dict, n node, count int) bool {
		changed := put(d, "First", reference(n.first))
		changed = put(d, "Last", reference(n.last)) || changed
		var value types.Object
		if count != 0 {
			value = types.Integer(count)
		}
		return put(d, "Count", value) || changed
	}
	for i := range slices.Backward(items) {
		n, d := nodes[i], items[i].dict
		count := -n.visible
		nodes[n.parent].visible++
		if items[i].open() {
			count = n.visible
			nodes[n.parent].visible += n.visible
		}
		changed := links(d, n, count)
		changed = put(d, "Parent", reference(n.parent)) || changed
		changed = put(d, "Prev", reference(n.before)) || changed
		if put(d, "Next", reference(n.after)) || changed {
			w.rewrite(items[i].ref)
		}
	}
	if links(root, nodes[top], nodes[top].visible) {
		w.rewrite(holder)
	}
	return nil
}

type place struct {
	source string
	index  int
}

// route is how the pages of the new file find each other.
type route struct {
	*writer
	changes  Changes
	places   map[place]int // of a page by where it comes from, the first one if it is there more than once
	own      *guide
	base     string // the source of the document's own pages
	inserted map[int]label
	contents [][]item // of each inserted file
}

func (w *writer) newRoute(changes Changes) *route {
	r := &route{writer: w, changes: changes, places: map[place]int{}, own: newGuide(w.file), inserted: map[int]label{}}
	for at, page := range slices.Backward(changes.Pages) {
		r.places[place{page.Source, page.Index}] = at
		if page.Origin == nil {
			r.base = page.Source
		}
	}
	return r
}

// take gets what the inserted pages bring along from their file.
func (r *route) take(from *guide, pages []int) {
	if !from.read(func() {
		list := from.labels()
		for _, at := range pages {
			if found, ok := labelOf(list, r.changes.Pages[at].Index); ok {
				r.inserted[at] = found
			}
		}
	}) {
		log.Warnf("page labels of an inserted file are damaged")
	}
	source := r.changes.Pages[pages[0]].Source
	if source == r.base {
		return
	}
	var items []item
	if !from.read(func() { items = r.entries(from, source) }) {
		log.Warnf("the table of contents of an inserted file is damaged")
	}
	r.contents = append(r.contents, items)
}

// entries returns those that come along, as they will be written.
func (r *route) entries(from *guide, source string) (items []item) {
	found := from.contents()
	for i, entry := range found {
		at, ok := r.places[place{source, entry.Page}]
		if !ok {
			at = NoPage
		}
		found[i].Page = at
	}
	for _, line := range Contents(nil, entriesOf(found)) {
		entry := found[line.Index]
		d := types.Dict{}
		if entry.Page >= 0 {
			d["Dest"] = append(types.Array{r.pages[entry.Page]}, entry.view...)
		}
		switch title := from.at(entry.dict["Title"]).(type) {
		case types.StringLiteral, types.HexLiteral:
			d["Title"] = title
		default:
			d["Title"] = types.StringLiteral("")
		}
		// Entries may share a long title.
		if from.spend(elements(d["Title"], 0)) != nil {
			from.damaged = true
			return items
		}
		if flags, ok := from.at(entry.dict["F"]).(types.Integer); ok {
			d["F"] = flags
		}
		if color, _ := from.at(entry.dict["C"]).(types.Array); len(color) == 3 {
			d["C"] = types.Array{from.number(color[0]), from.number(color[1]), from.number(color[2])}
		}
		if entry.open() {
			d["Count"] = types.Integer(1)
		}
		items = append(items, item{Entry: entry.Entry, dict: d})
	}
	return items
}

func (g *guide) number(o types.Object) types.Object {
	switch o := g.at(o).(type) {
	case types.Integer, types.Float:
		return o
	}
	return types.Integer(0)
}

// addContents puts the entries of inserted files into the table of contents.
func (r *route) addContents() error {
	if !slices.ContainsFunc(r.contents, func(items []item) bool { return len(items) > 0 }) {
		return nil
	}
	var own []item
	if !r.own.read(func() { own = r.own.contents() }) {
		log.Warnf("a damaged table of contents is left as it is")
		return nil
	}
	inserted := make([][]Entry, len(r.contents))
	for i, items := range r.contents {
		inserted[i] = entriesOf(items)
	}
	lines := Contents(entriesOf(own), inserted...)
	if len(lines) <= len(own) {
		return nil
	}
	items := make([]item, len(lines))
	for i, line := range lines {
		if line.File == 0 {
			items[i] = own[line.Index]
			continue
		}
		items[i] = r.contents[line.File-1][line.Index]
		var err error
		if items[i].ref, err = r.add(items[i].dict); err != nil {
			return err
		}
	}
	return r.link(items)
}

// redirect has the link of an inserted page lead to the same page as in its file, or else nowhere. A name means
// something else here, and PDFium drops the target when it copies that page later or not at all. Without the original
// only what PDFium wrote is known.
func (r *route) redirect(annot, original types.Dict, from *guide, source string) (changed bool) {
	if annot["Dest"] == nil && annot["A"] == nil && original["Dest"] == nil && original["A"] == nil {
		return false
	}
	if original == nil {
		r.own.read(func() { changed = r.unnamed(annot) })
		return changed
	}
	here := func(o types.Object) types.Object {
		index, view := from.target(o)
		at, ok := r.places[place{source, index}]
		if !ok {
			return nil
		}
		return append(types.Array{r.pages[at]}, view...)
	}
	put := func(key string, value types.Object) {
		changed = true
		if annot[key] = value; value == nil {
			delete(annot, key)
		}
	}
	from.read(func() {
		if original["Dest"] != nil {
			put("Dest", here(original["Dest"]))
		}
		theirs, _ := from.at(original["A"]).(types.Dict)
		if from.at(theirs["S"]) != types.Name("GoTo") {
			return
		}
		target := here(theirs["D"])
		if target == nil {
			put("A", nil)
			return
		}
		action := types.Dict{"S": types.Name("GoTo"), "D": target}
		r.own.read(func() {
			if copied, _ := r.own.at(annot["A"]).(types.Dict); copied["Next"] != nil {
				action["Next"] = copied["Next"]
			}
		})
		put("A", action)
	})
	return changed
}

func (r *route) unnamed(annot types.Dict) (changed bool) {
	leadsOut := func(o types.Object) bool {
		list, _ := r.own.at(o).(types.Array)
		return len(list) == 0
	}
	if annot["Dest"] != nil && leadsOut(annot["Dest"]) {
		delete(annot, "Dest")
		changed = true
	}
	action, _ := r.own.at(annot["A"]).(types.Dict)
	if r.own.at(action["S"]) == types.Name("GoTo") && leadsOut(action["D"]) {
		delete(annot, "A")
		changed = true
	}
	return changed
}

// relabel has every page keep its label.
func (r *route) relabel() error {
	moved := false
	for at, page := range r.changes.Pages {
		moved = moved || page.Origin != nil || page.Index != at
	}
	if !moved {
		return nil
	}
	var own []labels
	var list []labels
	sound := r.own.read(func() {
		own = r.own.labels()
		if len(own)+len(r.inserted) == 0 {
			return
		}
		var before label
		for at, page := range r.changes.Pages {
			found, ok := r.inserted[at]
			if page.Origin == nil {
				found, ok = labelOf(own, page.Index)
			}
			if !ok && len(own) == 0 {
				// Viewers count the pages of a document without labels.
				found = label{style: "D", number: at + 1}
			}
			if at == 0 || !found.follows(before) {
				list = append(list, labels{found, at})
				if r.spend(elements(found.prefix, 0)) != nil {
					r.own.damaged = true
					return
				}
			}
			before = found
		}
	})
	if !sound {
		log.Warnf("damaged page labels are left as they are")
		return nil
	}
	if len(list) == 0 {
		return nil
	}
	return r.putLabels(list)
}
