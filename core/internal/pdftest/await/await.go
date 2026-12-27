// Package await is how tests wait. A test waits for the thing itself and never for an amount of time, so it gives the
// same result on a slow or busy machine.
package await

import (
	"testing"
	"testing/synctest"
	"time"
)

// Only something that never happens takes this long. It says nothing about how fast something has to be.
const limit = 3 * time.Minute

// Next returns the next value of c. A closed channel gives the zero value.
func Next[T any](t testing.TB, c <-chan T, what string) T {
	t.Helper()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case value := <-c:
		return value
	case <-timer.C:
		t.Fatalf("waited in vain for %s", what)
		panic("unreachable")
	}
}

// Until returns once the condition holds. It is checked on the goroutine of the test.
func Until(t testing.TB, condition func() bool, what string) {
	t.Helper()
	for began := time.Now(); !condition(); time.Sleep(time.Millisecond) {
		if time.Since(began) > limit {
			t.Fatalf("waited in vain for %s", what)
		}
	}
}

// Pass lets time pass on the virtual clock of synctest, and then everything that is due happen. It panics outside of
// synctest, where real time would pass.
func Pass(d time.Duration) {
	synctest.Wait()
	time.Sleep(d)
	synctest.Wait()
}
