package tabwatch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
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

func newTestService(t *testing.T, p *probe) (*Service, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	svc := New(Config{Lifetime: t.Context(), Read: p.read, Interval: 10 * time.Millisecond,
		Notify: func(string) { calls.Add(1) }})
	t.Cleanup(func() { svc.SetWants(nil) })
	return svc, &calls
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
	svc, calls := newTestService(t, p)
	svc.SetWants([]seam.BrowserTabWant{{URL: "https://chat.example/thread", Selector: "#messages"}})
	time.Sleep(50 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("baseline fired %d notices, want 0", got)
	}
	// A change that moves for several ticks (a streamed answer) fires once it
	// holds for one full interval.
	p.set("hello world", true, nil)
	waitFor(t, "the settled change notice", func() bool { return calls.Load() == 1 })
	p.set("hello world!", true, nil)
	waitFor(t, "the second change notice", func() bool { return calls.Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	if got := calls.Load(); got != 2 {
		t.Fatalf("notices = %d, want 2 (one per settled change)", got)
	}
}

func TestMissingAndFailedReadsDoNotFire(t *testing.T) {
	p := &probe{found: true, text: "one"}
	svc, calls := newTestService(t, p)
	svc.SetWants([]seam.BrowserTabWant{{URL: "https://chat.example/t", Selector: "#m"}})
	time.Sleep(30 * time.Millisecond)
	p.set("", false, nil)
	time.Sleep(30 * time.Millisecond)
	p.set("", false, errors.New("renderer gone"))
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("missing/failed reads fired %d notices, want 0", got)
	}
	// The baseline survived: coming back with the same text does not fire,
	// coming back with new text does.
	p.set("one", true, nil)
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("returning with the baseline text fired %d notices, want 0", got)
	}
	p.set("two", true, nil)
	waitFor(t, "the notice after the tab returns with new text", func() bool { return calls.Load() == 1 })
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
