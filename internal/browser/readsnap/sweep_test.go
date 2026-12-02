package readsnap

import (
	"strings"
	"testing"
	"time"
)

func held(s *Store) (count int, total int64, armed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.byID), s.total, s.sweepTimer != nil
}

// waitEmpty polls until the store holds nothing, with no store use at all.
func waitEmpty(t *testing.T, s *Store, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		count, total, _ := held(s)
		if count == 0 && total == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("store still holds %d snapshots (%d bytes) %s after their TTL with no use", count, total, within)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// F3 (fetchpage review): an expired snapshot must not wait for the next
// call to be freed.
func TestIdleSweepFreesExpiredSnapshotsWithoutUse(t *testing.T) {
	s, logs := testStore(Options{IdleTTL: 60 * time.Millisecond})
	p := put(t, s, "tab1", "0123456789")
	if _, _, armed := held(s); !armed {
		t.Fatal("no idle timer armed after a Put on a real-clock store")
	}
	waitEmpty(t, s, 3*time.Second)
	if _, _, armed := held(s); armed {
		t.Fatal("the idle timer re-armed on an empty store")
	}
	refusal(t, next(s, "tab1", p), CodeCursorStale, string(ReasonExpired))
	if !strings.Contains(logs.String(), "browser read snapshots expired by the idle sweep") {
		t.Fatalf("no sweep DEBUG line: %s", logs.String())
	}
}

// The timer re-arms for the next expiry: a snapshot stored later than the
// first is still freed without any use of the store.
func TestIdleSweepRearmsForLaterSnapshots(t *testing.T) {
	s, _ := testStore(Options{IdleTTL: 120 * time.Millisecond})
	put(t, s, "tab1", "first")
	time.Sleep(70 * time.Millisecond)
	put(t, s, "tab2", "second")
	waitEmpty(t, s, 3*time.Second)
}

// A store with an injected clock keeps that clock as its only clock: no
// real-time timer is armed, and sweeping stays on use.
func TestInjectedClockArmsNoIdleTimer(t *testing.T) {
	clk := newClock()
	s, _ := testStore(Options{Now: clk.Now, IdleTTL: time.Millisecond})
	p := put(t, s, "tab1", "0123456789")
	if _, _, armed := held(s); armed {
		t.Fatal("an injected-clock store armed a real-time timer")
	}
	clk.Add(time.Second)
	refusal(t, next(s, "tab1", p), CodeCursorStale, string(ReasonExpired))
}
