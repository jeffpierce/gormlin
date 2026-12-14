package jobfiles

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// summarySinkHold keeps a publishing caller inside the state push until the
// test releases it, so the caller can observe the store while its own DAG
// summary refresh is still running (the refresh publishes its rows first).
type summarySinkHold struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newSummarySinkHold() *summarySinkHold {
	return &summarySinkHold{entered: make(chan struct{}), release: make(chan struct{})}
}

func (h *summarySinkHold) Changed(seam.StateTopic, string, int64) {
	h.once.Do(func() { close(h.entered) })
	<-h.release
}

func (h *summarySinkHold) letGo() {
	select {
	case <-h.release:
	default:
		close(h.release)
	}
}

// Close must wait for the summary refresh this store started rather than report
// it as a caller's operation. A read publishes the compact rows in the
// middle of the refresh, so a caller that has its page still sees the worker
// running; closing then returned ErrStoreBusy (github actions run 49227140029).
func TestCloseWaitsForItsOwnDAGSummaryRefresh(t *testing.T) {
	s, _, logs := activeSetStore(t, nil)
	hold := newSummarySinkHold()
	s.SetStateChangeSink(hold)
	t.Cleanup(hold.letGo)
	if _, err := s.ReadDAGSummaryPage(context.Background(), 0, "", projectSummaryJob); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hold.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the summary refresh never reached the state push")
	}
	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("close finished while the store's own summary refresh was still running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	hold.letGo()
	if err := <-closed; err != nil {
		t.Fatalf("close after the refresh finished: %v", err)
	}
	if logs.count("jobs close joined the dag summary refresh") != 1 {
		t.Fatalf("close did not record that it joined the refresh: %s", logs.String())
	}
}
