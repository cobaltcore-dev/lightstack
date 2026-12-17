package glance

import (
	"slices"
	"sync"
)

// writeHolds records the images a request of this process is writing, from before its claim until
// the request returns, whether its undo succeeded or not. A claim of this process that no request
// holds is one an undo failed to return to queued, and the sweep returns it (SweepInterruptedWrites);
// a claim a request holds is never touched, and no request can hold, and so claim, an image while
// the sweep resets it (withUnheld). Holds are counted, so a request whose claim fails does not
// release another's hold on the same image.
type writeHolds struct {
	mu sync.Mutex
	n  map[string]int
}

// hold records imageID as being written and returns the release, which the request defers.
func (w *writeHolds) hold(imageID string) (release func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.n == nil {
		w.n = map[string]int{}
	}
	w.n[imageID]++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.n[imageID]--; w.n[imageID] == 0 {
			delete(w.n, imageID)
		}
	}
}

// holds reports whether a request of this process is writing imageID.
func (w *writeHolds) holds(imageID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.n[imageID] > 0
}

// withUnheld runs reset with those of ids no request holds, and keeps every hold and release waiting
// until reset returns. A request holds its image before it claims it, so none can claim an image
// between this check and the reset: a reset compare-and-set on the claim's status and this process
// then matches only a claim whose request has ended, never a newer write of the same image.
func (w *writeHolds) withUnheld(ids []string, reset func(unheld []string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if unheld := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return w.n[id] > 0 }); len(unheld) > 0 {
		reset(unheld)
	}
}
