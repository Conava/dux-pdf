package doc

import "slices"

type FormKind string

const (
	NoForm     FormKind = ""
	NormalForm FormKind = "fields"
	XFAOnly    FormKind = "xfaOnly" // only Adobe's own format, with nothing to fill in here
	XFAToo     FormKind = "xfaToo"  // normal fields with a copy in Adobe's format
)

type FieldType string

const (
	TextField      FieldType = "text"
	Checkbox       FieldType = "checkbox"
	Radio          FieldType = "radio"
	Dropdown       FieldType = "dropdown"
	ListField      FieldType = "list"
	PushButton     FieldType = "button"
	SignatureField FieldType = "signature"
	OtherField     FieldType = "other" // a password, a file or a barcode
)

// Form is what a file says about its fields. Nothing in it changes when a field is filled in.
type Form struct {
	Kind   FormKind
	Fields []FormField
	// Pages has the places on each page in the order of the Tab key.
	Pages [][]Spot
	// Order has the fields with a Formula in the order they are calculated in.
	Order []int
}

// Spot is one place of a field, by indexes in Form.Fields and FormField.Places.
type Spot struct{ Field, Place int }

// HasUnknownFormula says whether the user has to work out some values by hand.
func (f *Form) HasUnknownFormula() bool {
	for i := range f.Fields {
		if f.Fields[i].Calculated && f.Fields[i].Formula == nil {
			return true
		}
	}
	return false
}

// HasValues is false for a form of buttons and signatures only.
func (f *Form) HasValues() bool {
	return slices.ContainsFunc(f.Fields, func(f FormField) bool { return f.Type.HoldsValue() && len(f.Places) > 0 })
}

// HasPresses is true for a form with a button that does something.
func (f *Form) HasPresses() bool {
	return slices.ContainsFunc(f.Fields, func(f FormField) bool {
		return slices.ContainsFunc(f.Places, func(p Place) bool { return p.Press != nil })
	})
}

// HoldsValue says whether the user can give it one.
func (t FieldType) HoldsValue() bool {
	switch t {
	case TextField, Checkbox, Radio, Dropdown, ListField:
		return true
	}
	return false
}

type FormField struct {
	Name  string // with the names of its parents, empty for a field that has none
	Label string
	Type  FieldType
	// ReadOnly is what the form says. It doesn't count for a calculation that isn't known here.
	ReadOnly bool
	// Locked means that the value must stay: a signature covers it, or it is more than can be handled.
	Locked   bool
	Required bool
	// Calculated without a Formula is a calculation that isn't known here.
	Calculated bool
	Formula    *Formula
	Format     *NumberFormat
	MaxLen     int  // 0 for any length
	Editable   bool // a drop-down that takes other values too
	Multi      bool // a list with several choices
	KeepsOne   bool // a chosen radio button can't be cleared
	Options    []Option
	// Values has the export values of a choice, and the state of a checkbox or a group of radio buttons, none for off.
	Values []string
	// Default is what a reset puts back. Unsettable says that the file has one that is more than can be handled.
	Default    []string
	Unsettable bool
	Places     []Place

	// What State.Form says about a field that was redacted: how often, and whether no place of it is left.
	emptied int
	gone    bool
}

// Fillable says whether the user may change the value.
func (f *FormField) Fillable() bool {
	return f.Type.HoldsValue() && f.Name != "" && !f.Locked && f.Formula == nil && (!f.ReadOnly || f.Calculated)
}

type Option struct {
	Export string `json:"export"`
	Label  string `json:"label"`
}

// Place is one spot where a field shows.
type Place struct {
	Page  int
	Index int // in the page's list of annotations, with entries that are none
	// Hidden is for what isn't on screen. It still takes the value.
	Hidden bool
	Look   FieldLook
	// On is the state of this button when it is chosen, and Export what that counts as in a calculation.
	On, Export string
	// States has the states the file has a look for.
	States []string
	// Drawn says that the file has a look for this place of a field that holds text.
	Drawn bool
	// Stale says that what the file shows here is not what the field holds.
	Stale bool
	// Press is what a click on a push button does here, nil for nothing.
	Press *Press
}

type PressKind string

const (
	PressSaveAs PressKind = "saveAs"
	PressPrint  PressKind = "print"
	PressReset  PressKind = "reset"
)

type Press struct {
	Kind PressKind
	// A reset is for the fields listed, by their index in Form.Fields, or with Exclude for all others.
	Fields  []int
	Exclude bool
}

type BorderStyle string

const (
	SolidBorder     BorderStyle = "solid"
	DashedBorder    BorderStyle = "dashed"
	BeveledBorder   BorderStyle = "beveled"
	InsetBorder     BorderStyle = "inset"
	UnderlineBorder BorderStyle = "underline"
)

type Align int

const (
	AlignLeft Align = iota
	AlignCenter
	AlignRight
)

type Mark string

const (
	CheckMark   Mark = "check"
	CrossMark   Mark = "cross"
	CircleMark  Mark = "circle"
	SquareMark  Mark = "square"
	DiamondMark Mark = "diamond"
	StarMark    Mark = "star"
)

// FieldLook is how a place of a field is drawn, in PDF user space.
type FieldLook struct {
	Rect        [4]float64  `json:"rect"`            // left, bottom, right, top
	Turns       int         `json:"turns,omitempty"` // quarter turns, like those of a page it is upright on
	Size        float64     `json:"size,omitempty"`  // of the text, 0 for one that fits
	Color       string      `json:"color,omitempty"`
	Align       Align       `json:"align,omitempty"`
	Multiline   bool        `json:"multiline,omitempty"`
	Comb        int         `json:"comb,omitempty"` // number of boxes for a letter each
	Fill        string      `json:"fill,omitempty"`
	Border      float64     `json:"border,omitempty"`
	BorderColor string      `json:"borderColor,omitempty"`
	BorderStyle BorderStyle `json:"borderStyle,omitempty"`
	Dash        []float64   `json:"dash,omitempty"`
	Mark        Mark        `json:"mark,omitempty"` // of a checkbox or a radio button
}

// Field is a filled field as it is drawn at one place.
type Field struct {
	Name   string    `json:"name"`
	Type   FieldType `json:"type"`
	Look   FieldLook `json:"look"`
	Values []string  `json:"values,omitempty"`
	Shown  string    `json:"shown,omitempty"` // in place of the value, for a number in its format
	// Options are those of a list around what is in sight. A drop-down only has the chosen one.
	Options []Option `json:"options,omitempty"`
	// State is that of a button, empty for off. On is the one it has when it is chosen, for a button drawn here.
	State  string `json:"state,omitempty"`
	On     string `json:"on,omitempty"`
	Hidden bool   `json:"hidden,omitzero"` // not on screen, although it takes the value
	Same   bool   `json:"same,omitzero"`   // the value is that of the file, which had no look for it
	After  int    `json:"after,omitzero"`  // how often the field was redacted before it got this value
}

type Function string

const (
	Sum      Function = "sum"
	Product  Function = "product"
	Average  Function = "average"
	Smallest Function = "smallest"
	Largest  Function = "largest"
)

// Formula calculates a field from others. Inputs are indexes in Form.Fields, and a field that is named twice counts
// twice. Names without a field are left out.
type Formula struct {
	Function Function
	Inputs   []int
}

// NumberFormat is how a number is shown and read.
type NumberFormat struct {
	Decimals       int
	Thousands      string // empty for none
	Decimal        string
	Red            bool // negative numbers
	Parentheses    bool // around negative numbers, in place of the minus
	Currency       string
	CurrencyBefore bool
}
