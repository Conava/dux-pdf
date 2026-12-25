package typeset

import (
	"errors"

	"github.com/go-text/typesetting/font/cff"
	ps "github.com/go-text/typesetting/font/cff/interpreter"
	"github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
)

// go-text ends a CFF2 glyph where the first subroutine it calls ends, which leaves out the rest of the letter.
var errCutOff = errors.New("its letters would be incomplete")

func checkCFF2(ld *opentype.Loader) error {
	raw, err := ld.RawTable(opentype.MustNewTag("CFF2"))
	if err != nil {
		return nil // another kind of font
	}
	table, err := cff.ParseCFF2(raw)
	if err != nil {
		return err
	}
	var machine ps.Machine
	for _, program := range table.Charstrings {
		finder := callFinder{variations: table.VarStore.ItemVariationDatas}
		if err := machine.Run(program, nil, nil, &finder); errors.Is(err, errCutOff) {
			return err
		}
	}
	return nil
}

// callFinder follows a glyph program up to its first call. The bytes of a hint mask can look like one, so
// it counts the hints to skip them.
type callFinder struct {
	hints      ps.CharstringReader
	variations []tables.ItemVariationData
	set        int
}

func (*callFinder) Context() ps.Context { return ps.Type2Charstring }

func (c *callFinder) Apply(state *ps.Machine, op ps.Operator) error {
	if !op.IsEscaped {
		switch op.Operator {
		case 10, 29: // callsubr, callgsubr
			return errCutOff
		case 1, 18: // hstem, hstemhm
			c.hints.Hstem(state)
		case 3, 23: // vstem, vstemhm
			c.hints.Vstem(state)
		case 19, 20: // hintmask, cntrmask
			c.hints.Hintmask(state)
		case 15: // vsindex
			if state.ArgStack.Top > 0 {
				c.set = int(state.ArgStack.Pop())
			}
		case 16: // blend
			return c.blend(state)
		}
	}
	state.ArgStack.Clear()
	return nil
}

// blend leaves its results on the stack, one for each value and its deltas.
func (c *callFinder) blend(state *ps.Machine) error {
	if state.ArgStack.Top < 1 {
		return errors.New("blend without a number")
	}
	deltas := 0
	if c.set >= 0 && c.set < len(c.variations) {
		deltas = len(c.variations[c.set].RegionIndexes)
	}
	values := int(state.ArgStack.Pop())
	if values < 0 || values*(deltas+1) > int(state.ArgStack.Top) {
		return errors.New("blend without its values")
	}
	state.ArgStack.Top -= int32(values * deltas)
	return nil
}
