package recovery

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/Conava/dux-pdf/core/internal/doc"
)

// The largest operation that the document takes has to fit into an entry, or everything after it is lost too.
func TestAFieldAtVeryManyPlacesComesBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		root := t.TempDir()
		field := doc.FilledField{Name: "a", Type: doc.TextField, Values: []string{"x"}, Shown: "x"}
		for i := range 20_000 {
			field.Places = append(field.Places, doc.FilledPlace{Page: "p7", Index: i, Drawn: true, Look: doc.FieldLook{
				Rect: [4]float64{1.25, 2.5, 100.125, 20.75}, Turns: 1, Size: 9.5, Color: "#000000", Multiline: true, Fill: "#ffffff",
				Border: 1, BorderColor: "#112233", BorderStyle: doc.DashedBorder, Dash: []float64{3, 2, 1, 2, 3, 2, 1, 2},
			}})
		}
		op := &doc.FormFill{Fields: []doc.FilledField{field}}
		state, err := doc.NewState("s1", []doc.Box{doc.A4}, doc.Meta{}, []string{"p7"})
		require.NoError(t, err)
		_, _, err = op.Apply(state, &doc.IDs{})
		require.NoError(t, err)

		j := Open(root).Begin(testStart(), inMemory(basePDF), "", unexpected(t))
		j.Append(Entry{Record: doc.Record{Action: doc.ActionApply, Op: op}}, nil)
		j.Append(title("after"), nil)
		j.Close()
		content, err := claimOne(t, root).Read("")
		require.NoError(t, err)
		require.Len(t, content.Entries, 2)
		require.Equal(t, op, content.Entries[0].Record.Op)
	})
}
