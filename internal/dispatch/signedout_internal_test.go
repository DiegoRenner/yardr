package dispatch

import (
	"sync"
	"sync/atomic"
	"testing"
)

// Crew sessions are kept side by side, so of the sessions of a signed-out
// kind seen working together one is told so: the kind comes off the set
// once, whoever takes it, and a kind that was never on it is told of to none.
func TestSignedOutKindIsTakenOnce(t *testing.T) {
	t.Parallel()
	var set signedOutKinds
	set.add("claude")
	var told atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if set.take("claude") {
				told.Add(1)
			}
			if set.take("kimi") {
				told.Add(100)
			}
		}()
	}
	wg.Wait()
	if got := told.Load(); got != 1 {
		t.Errorf("sessions told of a kind coming off the set: %d, want 1, all for the kind that was on it", got)
	}
}
