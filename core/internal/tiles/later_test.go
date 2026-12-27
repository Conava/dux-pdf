package tiles

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"

	"github.com/Conava/dux-pdf/core/internal/engine"
)

func TestWhatElseToHideIsFoundOutByTheDrawingAndNotByTheRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hidden := make(chan []int, 1)
		s, pictures := newStubStore(t, &stubEngine{trim: func(bool) {}, hang: func(r engine.RenderRequest) bool {
			hidden <- r.Hide
			return false
		}})
		loaded := make(chan struct{})
		s.Want("d1", Pages, 1, 0, []Want{{Page: "0", Rev: 1, Fit: 320}}, func(id string) (Page, bool) {
			page, ok := anyPage(id)
			page.Hide = []int{4, 7}
			page.HideToo = func() []int {
				<-loaded
				return []int{5, 4}
			}
			return page, ok
		})
		synctest.Wait()
		assert.Empty(t, pictures)
		close(loaded)
		assert.Empty(t, (<-pictures).Error)
		assert.Equal(t, []int{4, 5, 7}, <-hidden)
	})
}
