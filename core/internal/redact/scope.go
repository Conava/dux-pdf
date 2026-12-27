package redact

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"maps"
	"sync"
)

// scope is a dictionary of resources, and what of it the new content uses.
type scope struct {
	*run
	all     Dict
	lists   map[Name]Dict
	used    map[Name]map[Name]any
	fonts   map[Name]*fontUse
	odd     map[Name]bool // patterns
	counter int
	lent    bool                  // the resources of what the form is in
	fresh   map[Name]map[Name]any // new entries, which are used when the new content names them
}

func newScope(r *run, all Dict) *scope {
	return &scope{run: r, all: all, lists: map[Name]Dict{}, used: map[Name]map[Name]any{}, fonts: map[Name]*fontUse{}, odd: map[Name]bool{}, fresh: map[Name]map[Name]any{}}
}

func (s *scope) list(kind Name) Dict {
	list, ok := s.lists[kind]
	if !ok {
		list, _ = get[Dict](s.run, s.all[kind])
		s.lists[kind] = list
	}
	return list
}

func (s *scope) find(kind, name Name) any {
	if value, ok := s.fresh[kind][name]; ok {
		return value
	}
	return s.list(kind)[name]
}

// use returns the entry and keeps it in the resources.
func (s *scope) use(kind, name Name) any {
	value, ok := s.fresh[kind][name]
	if !ok {
		value, ok = s.list(kind)[name]
	}
	if ok {
		s.put(kind, name, value)
	}
	return value
}

func (s *scope) put(kind, name Name, value any) {
	if s.used[kind] == nil {
		s.used[kind] = map[Name]any{}
	}
	s.used[kind][name] = value
}

func (s *scope) new(kind Name, value any) Name {
	for {
		s.counter++
		name := Name(fmt.Sprintf("New%d", s.counter))
		if _, taken := s.list(kind)[name]; !taken {
			if s.fresh[kind] == nil {
				s.fresh[kind] = map[Name]any{}
			}
			s.fresh[kind][name] = value
			return name
		}
	}
}

type usedNames struct {
	entries map[Name]map[Name]any
	fonts   map[Name]bool
}

// takeUsed returns what was used so far and starts again.
func (s *scope) takeUsed() usedNames {
	names := usedNames{s.used, map[Name]bool{}}
	s.used = map[Name]map[Name]any{}
	for name, use := range s.fonts {
		names.fonts[name], use.set = use.set, false
	}
	return names
}

func (s *scope) putUsed(names usedNames) {
	s.used = names.entries
	for name, use := range s.fonts {
		use.set = names.fonts[name]
	}
}

// merge adds what a form without resources of its own takes from here.
func (s *scope) merge(o *scope) {
	if !o.lent {
		return
	}
	for kind, entries := range o.used {
		for name, value := range entries {
			s.put(kind, name, value)
		}
	}
	for name, use := range o.fonts {
		own := s.font(name)
		maps.Copy(own.codes, use.codes)
		own.set = own.set || use.set
	}
}

// surplus tells whether a form names something that it doesn't use. That can be what was removed elsewhere on the
// page, when both have the same list.
func (s *scope) surplus() bool {
	if s.lent {
		return false
	}
	for _, kind := range []Name{"XObject", "Pattern", "ExtGState", "Shading", "Properties"} {
		if len(s.list(kind)) > len(s.used[kind]) {
			return true
		}
	}
	return len(s.list("Font")) > len(s.fonts)
}

// fontUse has the codes of a font that are still shown.
type fontUse struct {
	*font
	codes   map[string]bool
	cut     bool // some codes were removed
	unnamed bool
	set     bool // the new content names it
}

func (s *scope) font(name Name) *fontUse {
	use, ok := s.fonts[name]
	if !ok {
		use = &fontUse{font: s.load(s.find("Font", name)), codes: map[string]bool{}}
		s.fonts[name] = use
	}
	return use
}

func (s *scope) unnamedFont(value any) *fontUse {
	return &fontUse{font: s.load(value), codes: map[string]bool{}, unnamed: true}
}

// rebuilt returns resources with only what is used.
func (s *scope) rebuilt() Dict {
	d := Dict{}
	for kind, entries := range s.used {
		list := Dict{}
		maps.Copy(list, entries)
		d[kind] = list
	}
	fonts := Dict{}
	for _, name := range sortedKeys(s.fonts) {
		use := s.fonts[name]
		value, ok := s.list("Font")[name]
		switch {
		case !ok || !use.set && len(use.codes) == 0:
		case len(use.codes) == 0:
			// The content still sets its size.
			fonts[name] = Dict{"Type": Name("Font"), "Subtype": Name("Type1"), "BaseFont": Name("Helvetica")}
		case use.cut:
			fonts[name] = s.withoutRemoved(use)
		default:
			fonts[name] = value
		}
	}
	if len(fonts) > 0 {
		d["Font"] = fonts
	}
	// These are used without being named.
	for _, name := range []Name{"DefaultGray", "DefaultRGB", "DefaultCMYK"} {
		if value, ok := s.list("ColorSpace")[name]; ok {
			if _, ok := d["ColorSpace"]; !ok {
				d["ColorSpace"] = Dict{}
			}
			d["ColorSpace"].(Dict)[name] = value
		}
	}
	return d
}

// Making one takes far longer than most streams.
var packers = sync.Pool{New: func() any { return zlib.NewWriter(nil) }}

func packed(d Dict, data []byte) *Stream {
	var b bytes.Buffer
	z := packers.Get().(*zlib.Writer)
	defer packers.Put(z)
	z.Reset(&b)
	_, _ = z.Write(data) // a Buffer has no errors
	_ = z.Close()
	d["Filter"] = Name("FlateDecode")
	return &Stream{Dict: d, Data: b.Bytes()}
}
