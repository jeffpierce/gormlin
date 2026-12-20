package tabwatch

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type probe struct {
	mu    sync.Mutex
	text  string
	found bool
	err   error
}

func (p *probe) set(text string, found bool, err error) {
	p.mu.Lock()
	p.text, p.found, p.err = text, found, err
	p.mu.Unlock()
}

func (p *probe) read(context.Context, seam.BrowserTabWant) (string, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.text, p.found, p.err
}

type notified struct {
	mu    sync.Mutex
	wants []seam.BrowserTabWant
}

func (n *notified) note(w seam.BrowserTabWant) {
	n.mu.Lock()
	n.wants = append(n.wants, w)
	n.mu.Unlock()
}

func (n *notified) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.wants)
}

func newTestService(t *testing.T, p *probe) (*Service, *notified) {
	t.Helper()
	n := &notified{}
	svc := New(Config{Lifetime: t.Context(), Read: p.read, Interval: 10 * time.Millisecond, Notify: n.note})
	t.Cleanup(func() { svc.SetWants(nil) })
	return svc, n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestBaselineThenSettledChangeNotifiesOnce(t *testing.T) {
	p := &probe{found: true, text: "hello"}
	svc, got := newTestService(t, p)
	want := seam.BrowserTabWant{URL: "https://chat.example/thread", Selector: "#messages"}
	svc.SetWants([]seam.BrowserTabWant{want})
	time.Sleep(50 * time.Millisecond)
	if n := got.count(); n != 0 {
		t.Fatalf("baseline fired %d notices, want 0", n)
	}
	// A change that moves for several ticks (a streamed answer) fires once it
	// holds for one full interval.
	p.set("hello world", true, nil)
	waitFor(t, "the settled change notice", func() bool { return got.count() == 1 })
	p.set("hello world!", true, nil)
	waitFor(t, "the second change notice", func() bool { return got.count() == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := got.count(); n != 2 {
		t.Fatalf("notices = %d, want 2 (one per settled change)", n)
	}
	got.mu.Lock()
	defer got.mu.Unlock()
	if got.wants[0] != want {
		t.Fatalf("notified want = %+v, want %+v", got.wants[0], want)
	}
}

func TestMissingAndFailedReadsDoNotFire(t *testing.T) {
	p := &probe{found: true, text: "one"}
	svc, got := newTestService(t, p)
	svc.SetWants([]seam.BrowserTabWant{{URL: "https://chat.example/t", Selector: "#m"}})
	time.Sleep(30 * time.Millisecond)
	p.set("", false, nil)
	time.Sleep(30 * time.Millisecond)
	p.set("", false, errors.New("renderer gone"))
	time.Sleep(30 * time.Millisecond)
	if n := got.count(); n != 0 {
		t.Fatalf("missing/failed reads fired %d notices, want 0", n)
	}
	// The baseline survived: coming back with the same text does not fire,
	// coming back with new text does.
	p.set("one", true, nil)
	time.Sleep(30 * time.Millisecond)
	if n := got.count(); n != 0 {
		t.Fatalf("returning with the baseline text fired %d notices, want 0", n)
	}
	p.set("two", true, nil)
	waitFor(t, "the notice after the tab returns with new text", func() bool { return got.count() == 1 })
}

// A missing read between two samples of a new text clears the pending change:
// the change has not been seen holding across two consecutive reads.
func TestMissingReadClearsThePendingChange(t *testing.T) {
	p := &probe{found: true, text: "base"}
	svc, got := newTestService(t, p)
	svc.SetWants([]seam.BrowserTabWant{{URL: "https://chat.example/t", Selector: "#m"}})
	time.Sleep(40 * time.Millisecond)
	p.set("changed", true, nil) // one sample: a candidate
	waitFor(t, "the candidate to be recorded", func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		for _, st := range svc.seen {
			return st.previous != st.reported
		}
		return false
	})
	p.set("", false, nil) // the gap
	waitFor(t, "the candidate to be cleared", func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		for _, st := range svc.seen {
			return st.previous == st.reported
		}
		return false
	})
	p.set("changed", true, nil) // the same text again: one sample, not two
	waitFor(t, "the new candidate", func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		for _, st := range svc.seen {
			return st.previous != st.reported
		}
		return false
	})
	time.Sleep(20 * time.Millisecond) // not yet two consecutive reads
	if n := got.count(); n > 1 {
		t.Fatalf("notices = %d", n)
	}
	waitFor(t, "the settled notice after the gap", func() bool { return got.count() == 1 })
}

func TestRemovedWantDropsState(t *testing.T) {
	p := &probe{found: true, text: "x"}
	svc, _ := newTestService(t, p)
	svc.SetWants([]seam.BrowserTabWant{{URL: "https://a.example/", Selector: "#m"}})
	waitFor(t, "the watch state", func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.seen) == 1
	})
	svc.SetWants(nil)
	waitFor(t, "the watch state to be dropped", func() bool {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		return len(svc.seen) == 0
	})
}
