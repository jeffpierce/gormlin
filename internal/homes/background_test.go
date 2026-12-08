package homes

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// Close stops background work and waits for it before it closes the stores,
// so work still reading a store at close does not leave it busy; after that,
// no new background work starts.
func TestCloseStopsBackgroundWorkBeforeTheStores(t *testing.T) {
	h, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var reads, afterStop atomic.Int64
	var stopped atomic.Bool
	running := make(chan struct{})
	if !h.Go(func(stop <-chan struct{}) {
		close(running)
		for {
			if stopped.Load() {
				afterStop.Add(1)
			}
			// A job that is not there is still a read through the store.
			if _, _, err := h.Jobs.ReadRetained("background-read"); errors.Is(err, jobfiles.ErrStoreClosed) {
				t.Errorf("read while open: %v", err)
				return
			}
			reads.Add(1)
			select {
			case <-stop:
				return
			default:
			}
		}
	}) {
		t.Fatal("open homes refused background work")
	}
	<-running
	if err := h.Close(); err != nil {
		t.Fatalf("close with background work reading the jobs store: %v", err)
	}
	stopped.Store(true)
	if reads.Load() == 0 {
		t.Fatal("the background work never ran")
	}
	if h.Go(func(<-chan struct{}) { t.Error("background work ran after close") }) {
		t.Fatal("closed homes accepted background work")
	}
	time.Sleep(10 * time.Millisecond)
	if n := afterStop.Load(); n != 0 {
		t.Fatalf("%d reads after the close returned", n)
	}
}
