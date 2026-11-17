package alerts

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// countingToasts counts delivery passes (each pass asks Available first) and
// the toasts sent.
type countingToasts struct {
	mu     sync.Mutex
	passes int
	sent   []time.Time
}

func (c *countingToasts) Available() bool {
	c.mu.Lock()
	c.passes++
	c.mu.Unlock()
	return true
}

func (c *countingToasts) Send(context.Context, ToastNotice) error {
	c.mu.Lock()
	c.sent = append(c.sent, time.Now())
	c.mu.Unlock()
	return nil
}

func (c *countingToasts) read() (int, []time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.passes, append([]time.Time(nil), c.sent...)
}

func eventually(t *testing.T, within time.Duration, done func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(within); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s within %s", what, within)
		}
	}
}

// The toast delivery reads the alert view once at start and then only when it
// changes: nothing runs while it stands still, and a new hold is toasted at once.
func TestToastDeliveryIdlesUntilTheAlertViewChanges(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, quietLog())
	sender := &countingToasts{}
	toast := NewToastDelivery(store, sender, quietLog())
	if err := toast.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(toast.Close)
	// Start asks Available once itself; the start pass asks it again.
	eventually(t, time.Second, func() bool { passes, _ := sender.read(); return passes >= 2 }, "no start pass")
	settled, _ := sender.read()
	time.Sleep(300 * time.Millisecond)
	if passes, _ := sender.read(); passes != settled {
		t.Fatalf("%d delivery passes ran with nothing changed", passes-settled)
	}
	recorded := time.Now()
	store.Record(seam.AlertEvent{ID: "hold:j1", EventKind: seam.AlertTaskHolding, HoldID: "j1", RunID: "j1"})
	eventually(t, time.Second, func() bool { _, sent := sender.read(); return len(sent) == 1 }, "the hold was not toasted")
	if _, sent := sender.read(); sent[0].Sub(recorded) > 100*time.Millisecond {
		t.Fatalf("toasted %s after the hold was recorded", sent[0].Sub(recorded))
	}
	// The toast's own delivery line is a change: one more pass reads it, then quiet.
	time.Sleep(2 * deliveryGap)
	quiet, _ := sender.read()
	time.Sleep(300 * time.Millisecond)
	if passes, sent := sender.read(); passes != quiet || len(sent) != 1 {
		t.Fatalf("after the toast: %d more passes, %d toasts", passes-quiet, len(sent))
	}
}

// badgeAuthority stands in for the alerts authority: it counts badge reads and
// raises its change signal when told.
type badgeAuthority struct {
	mu      sync.Mutex
	reads   int
	waiting int64
	changes statewatch.Hub
}

func (b *badgeAuthority) Read(context.Context) (seam.AlertsView, error) {
	return seam.AlertsView{}, nil
}
func (b *badgeAuthority) Apply(context.Context, seam.AlertPreferenceCommand) (seam.AlertApplyReceipt, error) {
	return seam.AlertApplyReceipt{}, nil
}
func (b *badgeAuthority) Subscribe() *statewatch.Signal { return b.changes.Subscribe() }
func (b *badgeAuthority) ReadBadge(context.Context) (seam.AlertBadgeObservation, time.Time, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reads++
	return seam.AlertBadgeObservation{Observed: true, WaitingCount: b.waiting}, time.Time{}, nil
}

type badgeWrites struct {
	mu     sync.Mutex
	counts []int64
}

func (w *badgeWrites) Available() bool { return true }
func (w *badgeWrites) Close()          {}
func (w *badgeWrites) Set(_ context.Context, o seam.AlertBadgeObservation) error {
	w.mu.Lock()
	w.counts = append(w.counts, o.WaitingCount)
	w.mu.Unlock()
	return nil
}

func TestTaskbarBadgeReadsOnlyOnChangeAndWritesOnlyWhatMoved(t *testing.T) {
	old := badgeGap
	badgeGap = 50 * time.Millisecond
	t.Cleanup(func() { badgeGap = old })
	authority, writes := &badgeAuthority{}, &badgeWrites{}
	delivery := NewTaskbarBadgeDelivery(authority, writes, quietLog())
	if err := delivery.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(delivery.Close)
	reads := func() int { authority.mu.Lock(); defer authority.mu.Unlock(); return authority.reads }
	written := func() []int64 {
		writes.mu.Lock()
		defer writes.mu.Unlock()
		return append([]int64(nil), writes.counts...)
	}
	eventually(t, time.Second, func() bool { return len(written()) == 1 }, "the start badge was not written")
	time.Sleep(300 * time.Millisecond)
	if n := reads(); n != 1 {
		t.Fatalf("%d badge reads with nothing changed, want the start read only", n)
	}
	delivery.CeilingsChanged()
	eventually(t, time.Second, func() bool { return reads() == 2 }, "a ceiling change was not read")
	if got := written(); len(got) != 1 {
		t.Fatalf("an unchanged badge was written again: %v", got)
	}
	authority.mu.Lock()
	authority.waiting = 3
	authority.mu.Unlock()
	authority.changes.WakeAll()
	eventually(t, time.Second, func() bool { got := written(); return len(got) == 2 && got[1] == 3 }, "the new waiting count was not written")
	delivery.Reapply()
	eventually(t, time.Second, func() bool { return len(written()) == 3 }, "a reapply did not write the badge again")
}
