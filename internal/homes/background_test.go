package homes

import (
	"context"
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
	if !h.Go("test read loop", func(stop <-chan struct{}) {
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
	if h.Go("test after close", func(<-chan struct{}) { t.Error("background work ran after close") }) {
		t.Fatal("closed homes accepted background work")
	}
	time.Sleep(10 * time.Millisecond)
	if n := afterStop.Load(); n != 0 {
		t.Fatalf("%d reads after the close returned", n)
	}
}

// A close that runs out of time while background work is still running names
// that work in its error, so its caller can say what is left undone.
func TestCloseWithinThatRunsOutOfTimeNamesTheBackgroundWork(t *testing.T) {
	h, err := Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	h.Go("record b (result_id=two)", func(<-chan struct{}) {})
	if !h.Go("record a (result_id=one)", func(<-chan struct{}) { <-release }) {
		t.Fatal("open homes refused background work")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = h.CloseWithin(ctx)
	var running *BackgroundStillRunning
	if !errors.Is(err, jobfiles.ErrStoreBusy) || !errors.As(err, &running) || len(running.Work) != 1 || running.Work[0] != "record a (result_id=one)" {
		t.Fatalf("a close that ran out of time did not name the work still running: %v", err)
	}
	close(release)
	again, cancelAgain := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelAgain()
	if err = h.CloseWithin(again); err != nil {
		t.Fatalf("close after the work finished: %v", err)
	}
}
