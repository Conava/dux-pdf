package doc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// As after inserting only the page with the totals from another file.
func TestATotalWithAMissingInputKeepsItsValue(t *testing.T) {
	for name, missing := range map[string][]int{"all": {0, 1}, "some": {1}} {
		t.Run(name, func(t *testing.T) {
			form := sheet(map[int]Formula{3: {Sum, []int{0, 1}}, 4: {Sum, []int{3}}}, 3, 4)
			form.Fields[3].Values, form.Fields[4].Values = []string{"100"}, []string{"100"}
			for _, i := range missing {
				form.Fields[i].Places[0].Page = 1
			}
			op, err := fillAt(formEnv(t, 1, *form), 0, 2, "7")
			require.NoError(t, err)
			assert.Equal(t, []string{"none"}, resultOf(op, "d"))
			assert.Equal(t, []string{"none"}, resultOf(op, "e"), "what builds on it goes on with the value it has")
		})
	}
}
