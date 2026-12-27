package pdfwrite

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// rule says what an object of a redacted file may have. Whatever it doesn't name can be a copy of something that is
// gone, so it goes too.
type rule struct {
	plain bool // numbers, names and yes or no, also in lists
	text  bool
	data  bool // it can be a stream
	whole bool // it belongs to something that stays, with all that it leads to
	// elsewhere is for a reference to something that has to be in the file for another reason.
	elsewhere bool
	keys      map[string]*rule // of a dictionary
	each      *rule            // for all entries of a dictionary that has names of its own, unless it is that of a stream
	list      *rule
	target    bool // a place in this document that something leads to
	tag       bool // an element of the structure
}

// ruleBook has the rules for the objects that a file starts with.
type ruleBook struct{ catalog, info *rule }

// ofStreams are keys that every stream may have.
var ofStreams = map[string]*rule{"Length": {plain: true}, "Filter": {plain: true}, "DecodeParms": {whole: true, plain: true}}

var rules = sync.OnceValue(func() ruleBook {
	keys := func(rest map[string]*rule, plain string) *rule {
		r := &rule{keys: map[string]*rule{}}
		maps.Copy(r.keys, rest)
		for _, key := range strings.Fields(plain) {
			r.keys[key] = &rule{plain: true}
		}
		return r
	}
	more := func(r *rule, text string) *rule {
		for _, key := range strings.Fields(text) {
			r.keys[key] = &rule{text: true, plain: true}
		}
		return r
	}
	type rs = map[string]*rule
	either := func(a, b *rule) *rule {
		both := *a
		both.plain, both.text, both.data = a.plain || b.plain, a.text || b.text, a.data || b.data
		both.whole, both.elsewhere = a.whole || b.whole, a.elsewhere || b.elsewhere
		if both.keys == nil {
			both.keys = b.keys
		}
		if both.each == nil {
			both.each = b.each
		}
		if both.list == nil {
			both.list = b.list
		}
		return &both
	}
	listed := func(r *rule) *rule { return &rule{list: r} }
	each := func(r *rule) *rule { return &rule{each: r} }
	plain := &rule{plain: true}
	whole := &rule{whole: true, plain: true, text: true, data: true}
	elsewhere := &rule{elsewhere: true, plain: true, text: true}
	places := &rule{elsewhere: true, plain: true, text: true, list: elsewhere}
	target := &rule{target: true}

	content := &rule{data: true, keys: rs{}}
	content.list = &rule{data: true, keys: rs{}}
	graphics, shown, font, resources := &rule{}, &rule{}, &rule{}, &rule{}
	layer := more(keys(nil, "Type P Intent"), "Name")
	layer.keys["OCGs"] = either(layer, listed(layer))
	expression := &rule{plain: true, keys: layer.keys}
	expression.list = expression
	layer.keys["VE"] = expression
	layer.keys["Usage"] = keys(rs{
		"Export": keys(nil, "ExportState"), "Zoom": keys(nil, "min max"), "Print": keys(nil, "Subtype PrintState"), "View": keys(nil, "ViewState"),
		"PageElement": keys(nil, "Subtype"),
	}, "")
	group := keys(rs{"CS": whole}, "Type S I K")
	mask := keys(rs{"G": shown, "TR": whole}, "Type S BC")
	mask.plain = true
	*graphics = *keys(rs{
		"Font": {list: either(font, plain)}, "SMask": mask, "BG": whole, "BG2": whole, "UCR": whole, "UCR2": whole, "TR": whole, "TR2": whole, "HT": whole,
	}, "Type LW LC LJ ML D RI OP op OPM FL SM SA BM ca CA AIS TK")
	*shown = *keys(rs{
		"Group": group, "Resources": resources, "OC": layer, "ColorSpace": whole, "Mask": either(shown, plain), "SMask": shown,
	}, "Type Subtype FormType BBox Matrix StructParent StructParents Width Height BitsPerComponent Intent ImageMask Decode Interpolate SMaskInData Matte")
	shown.data = true
	shown.keys["Mask"] = &rule{plain: true, data: true, keys: shown.keys}
	pattern := keys(rs{"Resources": resources, "Shading": whole, "ExtGState": graphics}, "Type PatternType PaintType TilingType BBox XStep YStep Matrix")
	pattern.data = true
	system := more(keys(nil, "Supplement"), "Registry Ordering")
	program := keys(nil, "Length1 Length2 Length3 Subtype")
	program.data = true
	encoding := keys(rs{"CIDSystemInfo": system, "UseCMap": plain}, "Type BaseEncoding Differences CMapName WMode")
	encoding.data, encoding.plain = true, true
	descriptor := keys(rs{"FontFile": program, "FontFile2": program, "FontFile3": program},
		"Type FontName Flags FontBBox ItalicAngle Ascent Descent Leading CapHeight XHeight StemV StemH FontWeight MissingWidth")
	*font = *keys(rs{
		"FontDescriptor": descriptor, "Encoding": encoding, "ToUnicode": content, "DescendantFonts": listed(font), "CIDSystemInfo": system,
		"CIDToGIDMap": {plain: true, data: true, keys: rs{}}, "CharProcs": each(content), "Resources": resources,
	}, "Type Subtype BaseFont FirstChar LastChar Widths DW W DW2 W2 FontBBox FontMatrix")
	property := more(keys(rs{"OCGs": layer.keys["OCGs"], "VE": expression, "Usage": layer.keys["Usage"]},
		"Type Subtype MCID BBox Attached P Intent"), "Name ActualText Alt E Lang")
	*resources = *keys(rs{
		"ExtGState": each(graphics), "ColorSpace": each(whole), "Pattern": each(pattern), "Shading": each(whole), "XObject": each(shown),
		"Font": each(font), "Properties": each(property),
	}, "ProcSet")

	file := more(keys(rs{"EF": each(whole), "CI": whole}, "Type FS V AFRelationship"), "F UF DOS Mac Unix Desc")
	file.text = true
	action := more(keys(rs{
		"JS": {text: true, data: true, keys: rs{}}, "D": places, "F": file, "Fields": places, "T": places, "AN": elsewhere, "Annotation": elsewhere,
		"State": places, "R": whole, "TA": whole, "V": whole, "Win": whole, "Unix": whole, "Mac": whole, "Sound": whole,
	}, "Type S NewWindow IsMap N Flags H O OP Volume Synchronous Repeat Mix PreserveRB Base"), "URI CharSet")
	action.keys["Next"] = either(action, listed(action))
	actions := each(action)
	annot := &rule{}
	*annot = *more(keys(rs{
		"AP": each(&rule{data: true, keys: shown.keys, each: shown}), "BS": keys(nil, strings.Join(lineEntries["BS"], " ")), "BE": keys(nil, strings.Join(lineEntries["BE"], " ")), "OC": layer, "P": elsewhere, "IRT": elsewhere,
		"Popup": annot, "Parent": annot, "Dest": target, "A": action, "PA": action, "AA": actions, "FS": file, "RO": shown,
		"RC": {text: true, data: true, keys: rs{}}, "RV": {text: true, data: true, keys: rs{}},
		"MK":   more(keys(rs{"IF": keys(nil, "SW S A FB"), "I": shown, "RI": shown, "IX": shown}, "R BC BG TP"), "CA RC AC"),
		"Kids": listed(annot), "V": whole, "DV": whole, "Lock": whole, "SV": whole, "Sound": whole, "Movie": whole, "FixedPrint": whole,
		"RichMediaContent": whole, "RichMediaSettings": whole, "3DD": whole, "3DV": whole, "3DA": whole, "3DB": whole,
	}, "Type Subtype Rect F C Border AS StructParent H M RT IT Open Name QuadPoints InkList Vertices L LE IC LL LLE LLO Cap CP CO Q CL RD Sy BM CA ca "+
		"FT Ff MaxLen TI I Repeat Rotate"),
		"NM M Contents T TU TM Subj CreationDate DA DS Lang State StateModel Opt OverlayText")

	labels := &rule{}
	*labels = *more(keys(rs{"Kids": listed(labels), "Nums": listed(more(keys(nil, "Type S St"), "P"))}, "Limits"), "")
	labels.keys["Nums"].list.plain = true
	named := func(value *rule) *rule {
		tree := &rule{}
		either := *value
		either.text = true
		*tree = *more(keys(rs{"Kids": listed(tree), "Names": listed(&either)}, ""), "Limits")
		return tree
	}
	entry := &rule{}
	*entry = *more(keys(rs{"First": entry, "Last": entry, "Next": entry, "Prev": entry, "Parent": entry, "Dest": target, "A": action}, "Type Count C F"), "Title")

	inForm := keys(rs{"Font": each(font), "Encoding": each(encoding)}, "ProcSet")
	form := more(keys(rs{"Fields": listed(annot), "CO": places, "DR": inForm}, "NeedAppearances SigFlags Q"), "DA")

	space := more(keys(rs{"RoleMapNS": {each: &rule{plain: true, list: elsewhere}}}, "Type"), "NS")
	element := &rule{}
	below := &rule{plain: true, keys: map[string]*rule{}, tag: true}
	below.list = below
	*element = *more(keys(rs{
		"P": elsewhere, "Pg": elsewhere, "K": below, "A": whole, "NS": space, "Obj": elsewhere, "Stm": elsewhere, "StmOwn": elsewhere,
	}, "Type S C R MCID PhoneticAlphabet"), "T Lang Alt E ActualText Phoneme")
	below.keys = element.keys
	parents := &rule{}
	*parents = *keys(rs{"Kids": listed(parents), "Nums": listed(&rule{plain: true, elsewhere: true, list: elsewhere})}, "Limits")
	tags := keys(rs{"K": below, "ParentTree": parents, "RoleMap": each(plain), "ClassMap": each(whole), "Namespaces": listed(space)}, "Type ParentTreeNextKey")

	groups := &rule{elsewhere: true, text: true}
	groups.list = groups
	config := keys(rs{
		"ON": groups, "OFF": groups, "Order": groups, "RBGroups": groups, "Locked": groups,
		"AS": listed(keys(rs{"OCGs": groups}, "Event Category")),
	}, "BaseState Intent ListMode")

	preferences := keys(nil, "HideToolbar HideMenubar HideWindowUI FitWindow CenterWindow DisplayDocTitle NonFullScreenPageMode Direction ViewArea ViewClip "+
		"PrintArea PrintClip PrintScaling Duplex PickTrayByPDFSize PrintPageRange NumCopies Enforce")
	catalog := more(keys(rs{
		"PageLabels": labels, "ViewerPreferences": preferences, "Outlines": entry, "OpenAction": action, "AA": actions,
		"Names": keys(rs{"JavaScript": named(action), "EmbeddedFiles": named(file), "Renditions": named(whole)}, ""),
		"URI":   more(keys(nil, ""), "Base"), "AcroForm": form, "StructTreeRoot": tags, "MarkInfo": keys(nil, "Marked UserProperties Suspects"), "Collection": whole, "Perms": whole,
		"OutputIntents": listed(more(keys(rs{"DestOutputProfile": whole}, "Type S"), "OutputCondition OutputConditionIdentifier RegistryName Info")),
		"OCProperties":  keys(rs{"OCGs": groups, "D": config, "Configs": listed(config)}, ""), "AF": either(file, listed(file)),
		"Pages": pagesRule(annot, resources, content, group, actions),
	}, "Type Version PageLayout PageMode NeedsRendering"), "Lang")
	return ruleBook{catalog: catalog, info: more(keys(nil, "Trapped"), strings.Join(keptOfInfo, " "))}
})

func pagesRule(annot, resources, content, group, actions *rule) *rule {
	plain := &rule{plain: true}
	node := &rule{keys: map[string]*rule{
		"Annots": {list: annot}, "Resources": resources, "Contents": content, "Group": group, "AA": actions, "Trans": {keys: map[string]*rule{}},
		"StructParents": plain, "Count": plain,
	}}
	for _, key := range strings.Fields("Type S D Dm M Di SS B") {
		node.keys["Trans"].keys[key] = plain
	}
	for _, key := range keptOfPage {
		if node.keys[key] == nil {
			node.keys[key] = plain
		}
	}
	node.keys["Kids"] = &rule{list: node}
	node.keys["Parent"] = node
	return node
}

// ruled goes through the file from its catalog and removes what no rule allows.
type ruled struct {
	*writer
	seen    map[int]map[*rule]bool
	last    bool // when it is known what is in the file for a reason of its own
	reached map[int]bool
	guide   *guide
	roles   map[string]bool // names that elements of the structure use
	// followed are the objects that were gone through without a rule.
	followed map[int]bool
}

// keepRules removes what no rule allows, and changes nothing in a file that keeps them already.
func (w *writer) keepRules() (*ruled, error) {
	catalog, err := w.Catalog()
	if err != nil {
		return nil, err
	}
	r := &ruled{writer: w, reached: map[int]bool{w.Root.ObjectNumber.Value(): true}, guide: newGuide(w.file), roles: map[string]bool{}}
	r.guide.read(r.guide.names) // the list of named places goes before the links are read
	for _, r.last = range []bool{false, true} {
		if r.last {
			if err := errors.Join(r.layers(catalog), r.usedRoles(catalog), r.parentTree(catalog)); err != nil {
				return nil, err
			}
		}
		r.seen, r.followed = map[int]map[*rule]bool{}, map[int]bool{}
		if _, _, err := r.keep(catalog, rules().catalog, *w.Root, 0); err != nil {
			return nil, err
		}
		if w.Info != nil {
			if _, _, err := r.keep(*w.Info, rules().info, *w.Info, 0); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// layers leaves out those that nothing is on any more.
func (r *ruled) layers(catalog types.Dict) error {
	all, err := lenient[types.Dict](r.file, catalog["OCProperties"])
	if all == nil || err != nil {
		return err
	}
	changed := false
	var filter func(o types.Object, depth int) (types.Object, bool)
	filter = func(o types.Object, depth int) (types.Object, bool) {
		if ref, ok := o.(types.IndirectRef); ok {
			if found, _ := r.Dereference(ref); entries(found) != nil {
				return o, r.reached[ref.ObjectNumber.Value()]
			}
		}
		found, _ := r.Dereference(o)
		list, ok := found.(types.Array)
		if !ok {
			return o, found != nil
		}
		left := types.Array{}
		some := false
		for _, entry := range list {
			kept, stays := filter(entry, depth+1)
			if stays && depth < maxDepth {
				left = append(left, kept)
				_, isText := unescaped(kept)
				some = some || !isText
			}
		}
		changed = changed || len(left) < len(list)
		return left, some || len(list) == 0
	}
	lists := func(d types.Dict, keys ...string) {
		for _, key := range keys {
			if d[key] == nil {
				continue
			}
			if kept, stays := filter(d[key], 0); stays {
				d[key] = kept
			} else {
				delete(d, key)
				changed = true
			}
		}
	}
	lists(all, "OCGs")
	if all["OCGs"] == nil {
		delete(catalog, "OCProperties")
		r.rewrite(*r.Root)
		return nil
	}
	configs, err := lenient[types.Array](r.file, all["Configs"])
	if err != nil {
		return err
	}
	touched := types.Array{all["Configs"]}
	for _, o := range append(types.Array{all["D"]}, configs...) {
		d, err := lenient[types.Dict](r.file, o)
		if err != nil {
			return err
		}
		lists(d, "ON", "OFF", "Order", "RBGroups", "Locked")
		uses, err := lenient[types.Array](r.file, d["AS"])
		if err != nil {
			return err
		}
		for _, use := range uses {
			event, err := lenient[types.Dict](r.file, use)
			if err != nil {
				return err
			}
			lists(event, "OCGs")
			touched = append(touched, use)
		}
		touched = append(touched, d["AS"], o)
	}
	if !changed {
		return nil
	}
	for _, o := range append(touched, catalog["OCProperties"]) {
		r.rewriteEntry(o)
	}
	return nil
}

// parentTree leaves out the pages and annotations that have no elements any more. Even empty places count them.
func (r *ruled) parentTree(catalog types.Dict) error {
	root, err := lenient[types.Dict](r.file, catalog["StructTreeRoot"])
	if err != nil || root["ParentTree"] == nil {
		return err
	}
	there := func(o types.Object) bool {
		ref, ok := o.(types.IndirectRef)
		return ok && r.reached[ref.ObjectNumber.Value()]
	}
	var left types.Array
	changed := false
	sound := r.guide.read(func() {
		r.guide.tree(root["ParentTree"], "Nums", func(key, value types.Object) {
			stays := there(value)
			if list, _ := r.guide.at(value).(types.Array); list != nil {
				stays = slices.ContainsFunc(list, there)
			}
			if changed = changed || !stays; stays {
				left = append(left, key, value)
			}
		})
	})
	if sound && !changed {
		return nil
	}
	if delete(root, "ParentTree"); len(left) > 0 {
		if root["ParentTree"], err = r.add(types.Dict{"Nums": left}); err != nil {
			return err
		}
	}
	r.rewriteEntry(catalog["StructTreeRoot"])
	return r.spend(len(left))
}

// usedRoles leaves out what custom names of elements mean when no element has them.
func (r *ruled) usedRoles(catalog types.Dict) error {
	root, err := lenient[types.Dict](r.file, catalog["StructTreeRoot"])
	if err != nil {
		return err
	}
	for _, key := range []string{"RoleMap", "ClassMap"} {
		all, err := lenient[types.Dict](r.file, root[key])
		if err != nil {
			return err
		}
		used := map[string]bool{}
		for role := range r.roles {
			for !used[role] {
				used[role] = true
				if next, ok := all[role].(types.Name); ok {
					role = next.Value()
				}
			}
		}
		before := len(all)
		maps.DeleteFunc(all, func(role string, _ types.Object) bool { return !used[role] })
		if len(all) < before {
			if ref, ok := root[key].(types.IndirectRef); ok {
				r.rewrite(ref)
			}
			r.rewriteEntry(catalog["StructTreeRoot"])
		}
	}
	return nil
}

const deepest = 5000 // entries of contents follow each other like this

// keep returns what stays of an object that is written in holder.
func (r *ruled) keep(o types.Object, by *rule, holder types.IndirectRef, depth int) (left types.Object, stays bool, err error) {
	if depth > deepest {
		return nil, false, errors.New("objects lie too deep in each other")
	}
	if err := r.spend(1); err != nil {
		return nil, false, err
	}
	if by.target {
		return r.target(o, holder)
	}
	inside := holder
	if ref, ok := o.(types.IndirectRef); ok {
		number := ref.ObjectNumber.Value()
		if by.elsewhere && by.keys == nil {
			found, err := r.Dereference(ref)
			if err != nil {
				return nil, false, err
			}
			switch found.(type) {
			case types.Dict, types.StreamDict:
				return o, !r.last || r.reached[number], nil
			}
		}
		if r.seen[number][by] {
			return o, true, nil
		}
		if r.seen[number] == nil {
			r.seen[number] = map[*rule]bool{}
		}
		r.seen[number][by], r.reached[number] = true, true
		inside = ref
	}
	found, err := r.Dereference(o)
	if err != nil {
		return nil, false, err
	}
	kept, stays, changed, err := r.value(found, by, inside, depth)
	switch {
	case err != nil || !stays:
		return nil, false, err
	case inside != holder:
		if _, isList := kept.(types.Array); !changed && !isList {
			break
		}
		entry, ok := r.FindTableEntryForIndRef(&inside)
		if !ok {
			return nil, false, fmt.Errorf("no object %d", inside.ObjectNumber.Value())
		}
		// What changed further inside has noted that already.
		if entry.Object = kept; changed {
			r.rewrite(inside)
		}
	case changed:
		r.rewrite(holder)
	}
	if inside != holder {
		return o, true, nil
	}
	return kept, true, nil
}

// target gives a place by its page, since the name of one can be a heading that is gone.
func (r *ruled) target(o types.Object, holder types.IndirectRef) (left types.Object, stays bool, err error) {
	found, err := r.Dereference(o)
	if err != nil {
		return nil, false, err
	}
	list, isList := found.(types.Array)
	if _, isRef := o.(types.IndirectRef); isList && !isRef && len(list) > 0 {
		if page, ok := list[0].(types.IndirectRef); ok {
			_, known := r.guide.numbers[page.ObjectNumber.Value()]
			simple := !slices.ContainsFunc(list[1:], func(o types.Object) bool {
				switch o.(type) {
				case nil, types.Name, types.Integer, types.Float:
					return false
				}
				return true
			})
			if known && simple {
				return o, true, nil
			}
		}
	}
	page, view := NoPage, types.Array(nil)
	r.guide.read(func() { page, view = r.guide.target(o) })
	if page < 0 {
		return nil, false, nil
	}
	r.rewrite(holder)
	return append(types.Array{r.pages[page]}, view...), true, nil
}

func (r *ruled) value(found types.Object, by *rule, inside types.IndirectRef, depth int) (left types.Object, stays, changed bool, err error) {
	if by.whole {
		changed, err = r.follow(found, inside, depth)
		return found, true, changed, err
	}
	switch v := found.(type) {
	case nil:
		return nil, true, false, nil
	case types.Dict:
		if by.keys == nil && by.each == nil {
			return nil, false, false, nil
		}
		changed, err = r.entries(v, by, nil, inside, depth)
		return v, true, changed, err
	case types.StreamDict:
		if !by.data {
			return nil, false, false, nil
		}
		changed, err = r.entries(v.Dict, by, ofStreams, inside, depth)
		return v, true, changed, err
	case types.Array:
		return r.listOf(v, by, inside, depth)
	case types.StringLiteral, types.HexLiteral:
		return v, by.text, false, nil
	}
	return found, by.plain, false, nil
}

func (r *ruled) entries(d types.Dict, by *rule, always map[string]*rule, inside types.IndirectRef, depth int) (changed bool, err error) {
	if by.tag {
		r.noteRoles(d)
	}
	for _, key := range sortedKeys(d) {
		next := by.keys[key]
		if by.each != nil && always == nil {
			next = by.each
		}
		if always[key] != nil {
			next = always[key]
		}
		if key == "D" && d["S"] == types.Name("GoTo") {
			next = &rule{target: true}
		}
		if next == nil {
			delete(d, key)
			changed = true
			continue
		}
		left, stays, err := r.keep(d[key], next, inside, depth+1)
		if err != nil {
			return false, err
		}
		if !stays {
			delete(d, key)
			changed = true
			continue
		}
		d[key] = left
	}
	return changed, nil
}

func (r *ruled) listOf(list types.Array, by *rule, inside types.IndirectRef, depth int) (left types.Object, stays, changed bool, err error) {
	each := by.list
	if each == nil {
		if !by.plain && !by.text {
			return nil, false, false, nil
		}
		each = &rule{plain: by.plain, text: by.text, elsewhere: by.elsewhere}
		each.list = each
		if by.keys != nil {
			each = by // the same kind once more
		}
	}
	own := slices.Clone(list)
	for i, entry := range list {
		kept, stays, err := r.keep(entry, each, inside, depth+1)
		if err != nil {
			return nil, false, false, err
		}
		if !stays {
			kept = nil // so that the others keep their places
			changed = true
		}
		own[i] = kept
	}
	return own, true, changed, nil
}

func (r *ruled) noteRoles(element types.Dict) {
	for _, key := range []string{"S", "C"} {
		names, _ := r.Dereference(element[key])
		list, isList := names.(types.Array)
		if !isList {
			list = types.Array{names}
		}
		for _, o := range list {
			if name, ok := o.(types.Name); ok {
				r.roles[name.Value()] = true
			}
		}
	}
}

// follow notes all that something leads to. A page is only in the file for its own sake, so what leads to another one
// leads nowhere.
func (r *ruled) follow(o types.Object, holder types.IndirectRef, depth int) (changed bool, err error) {
	if depth > deepest {
		return false, errors.New("objects lie too deep in each other")
	}
	if err := r.spend(1); err != nil {
		return false, err
	}
	switch o := o.(type) {
	case types.IndirectRef:
		number := o.ObjectNumber.Value()
		if r.followed[number] {
			return false, nil
		}
		r.followed[number] = true
		found, err := r.Dereference(o)
		if err != nil || r.isPage(found) {
			return false, err
		}
		r.reached[number] = true
		inside, err := r.follow(found, o, depth+1)
		if inside {
			r.rewrite(o)
		}
		return false, err
	case types.Array:
		for i, entry := range o {
			if r.last && r.strayPage(entry) {
				o[i], changed = nil, true
				continue
			}
			inside, err := r.follow(entry, holder, depth+1)
			if err != nil {
				return false, err
			}
			changed = changed || inside
		}
	case types.Dict:
		for _, key := range sortedKeys(o) {
			if r.last && r.strayPage(o[key]) {
				delete(o, key)
				changed = true
				continue
			}
			inside, err := r.follow(o[key], holder, depth+1)
			if err != nil {
				return false, err
			}
			changed = changed || inside
		}
	case types.StreamDict:
		return r.follow(o.Dict, holder, depth+1)
	}
	return changed, nil
}

func (r *ruled) isPage(o types.Object) bool {
	d, ok := o.(types.Dict)
	return ok && (d["Type"] == types.Name("Page") || d["Type"] == types.Name("Pages"))
}

func (r *ruled) strayPage(o types.Object) bool {
	ref, ok := o.(types.IndirectRef)
	if !ok || r.reached[ref.ObjectNumber.Value()] {
		return false
	}
	found, _ := r.Dereference(ref)
	return r.isPage(found)
}
