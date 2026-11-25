package ownership

import (
	"context"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// passCounter counts the watch's own per-wake DEBUG line.
type passCounter struct{ passes atomic.Int64 }

func (c *passCounter) Enabled(context.Context, slog.Level) bool { return true }
func (c *passCounter) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "browser ownership watch pass" {
		c.passes.Add(1)
	}
	return nil
}
func (c *passCounter) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *passCounter) WithGroup(string) slog.Handler      { return c }

func newWatchedAuthority(t *testing.T) (*Authority, *passCounter) {
	t.Helper()
	counter := &passCounter{}
	log := slog.New(counter)
	db, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	a, err := New(context.Background(), NewStore(db), "target-1", 1, seam.SurfaceEndpoint{EndpointID: "endpoint-1"},
		func(context.Context, string) error { return nil }, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	return a, counter
}

func testActor() seam.BrowserActor {
	return seam.BrowserActor{OperationID: "op-1", ConversationID: "conv-1", StandingAgentID: "agent-1", AcceptedAt: time.Now().UTC()}
}

func waitForState(t *testing.T, a *Authority, state seam.BrowserOwnerState, cause string, within time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	for {
		s := a.Snapshot()
		if s.State == state && strings.HasPrefix(s.Cause, cause) {
			return time.Since(start)
		}
		if time.Since(start) > within {
			t.Fatalf("state=%s cause=%s after %s, want %s/%s", s.State, s.Cause, within, state, cause)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// With human ownership and no handback offer the watch waits on nothing but
// a change: no pass runs while nothing happens.
func TestOwnershipWatchIsIdleWithoutAnAgentOwner(t *testing.T) {
	_, counter := newWatchedAuthority(t)
	time.Sleep(100 * time.Millisecond)
	settled := counter.passes.Load()
	if settled == 0 {
		t.Fatal("the watch made no start pass")
	}
	time.Sleep(400 * time.Millisecond)
	if got := counter.passes.Load(); got != settled {
		t.Fatalf("the watch ran %d passes while idle", got-settled)
	}
}

// The owning operation ending hands input back at once, not on a later tick.
func TestOwnershipWatchReleasesWhenTheOperationEnds(t *testing.T) {
	a, _ := newWatchedAuthority(t)
	lifetime := make(chan struct{})
	if _, err := a.Acquire(context.Background(), testActor(), "", lifetime); err != nil {
		t.Fatal(err)
	}
	if s := a.Snapshot(); s.State != "agent" {
		t.Fatalf("state after acquire = %s", s.State)
	}
	close(lifetime)
	took := waitForState(t, a, "human", "operation_ended", time.Second)
	if took > 150*time.Millisecond {
		t.Fatalf("release took %s after the operation ended", took)
	}
	t.Logf("released %s after the operation ended", took)
}

// The lease's expiry alone, with no other event, hands input back.
func TestOwnershipWatchReleasesAtLeaseExpiry(t *testing.T) {
	prior := leaseDuration
	leaseDuration = 200 * time.Millisecond
	t.Cleanup(func() { leaseDuration = prior })
	a, _ := newWatchedAuthority(t)
	acquired := time.Now()
	if _, err := a.Acquire(context.Background(), testActor(), "", make(chan struct{})); err != nil {
		t.Fatal(err)
	}
	waitForState(t, a, "human", "lease_expired", 2*time.Second)
	if took := time.Since(acquired); took < 150*time.Millisecond || took > time.Second {
		t.Fatalf("lease released %s after acquire, want about %s", took, leaseDuration)
	} else {
		t.Logf("lease released %s after acquire", took)
	}
}
