package imageimport

import (
	"context"
	"log/slog"
	"sync"
	"testing"
	"time"
)

// expiryPasses records the expiry loop's own per-wake DEBUG line.
type expiryPasses struct {
	mu   sync.Mutex
	next []time.Time
}

func (e *expiryPasses) Enabled(context.Context, slog.Level) bool { return true }
func (e *expiryPasses) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "image import expiry pass" {
		return nil
	}
	var next time.Time
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "next_expiry_at" {
			next, _ = a.Value.Any().(time.Time)
		}
		return true
	})
	e.mu.Lock()
	e.next = append(e.next, next)
	e.mu.Unlock()
	return nil
}
func (e *expiryPasses) WithAttrs([]slog.Attr) slog.Handler { return e }
func (e *expiryPasses) WithGroup(string) slog.Handler      { return e }
func (e *expiryPasses) passes() []time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]time.Time(nil), e.next...)
}

// No session: no pass and no timer. A begun upload re-arms the timer for its
// deadline at once, and that deadline alone, with no other request, expires
// the upload and then drops its record.
func TestImageImportExpiryIsArmedOnlyForSessions(t *testing.T) {
	prior := sessionTTL
	sessionTTL = 200 * time.Millisecond
	t.Cleanup(func() { sessionTTL = prior })
	passes := &expiryPasses{}
	s := New(context.Background(), nil, slog.New(passes))
	t.Cleanup(s.Close)
	sink := &importSink{}
	s.SetStateChangeSink(sink)

	time.Sleep(100 * time.Millisecond)
	idle := passes.passes()
	time.Sleep(400 * time.Millisecond)
	if got := passes.passes(); len(idle) != 1 || !idle[0].IsZero() || len(got) != len(idle) {
		t.Fatalf("idle passes %v then %v; want one start pass with no timer, then none", idle, got)
	}

	begun := time.Now()
	reply, err := s.Handle(context.Background(), "owner", Request{Action: ActionBegin, DraftID: "draft", RequestID: "req", Size: 10, Filename: "a.png"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 100*time.Millisecond, func() bool { return len(passes.passes()) > len(idle) }, "a begun upload did not wake the expiry loop")
	if armed := passes.passes()[len(idle)]; armed.IsZero() || armed.Sub(begun) > sessionTTL+50*time.Millisecond {
		t.Fatalf("after begin the timer was armed for %v, want the upload's deadline", armed)
	}

	waitFor(t, 2*time.Second, func() bool { return sink.moved.Load() == 1 }, "the upload did not expire at its deadline")
	if took := time.Since(begun); took < 150*time.Millisecond || took > time.Second {
		t.Fatalf("upload expired %s after begin, want about %s", took, sessionTTL)
	}
	if sink.scope.Load() != reply.UploadID {
		t.Fatalf("expired upload %v, want %s", sink.scope.Load(), reply.UploadID)
	}
	waitFor(t, 2*time.Second, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.sessions) == 0
	}, "the expired upload's record was not dropped at its expiry")
	waitFor(t, 100*time.Millisecond, func() bool {
		all := passes.passes()
		return all[len(all)-1].IsZero()
	}, "with no session left the timer stayed armed")
	t.Logf("expired %s after begin; %d passes in all", time.Since(begun), len(passes.passes()))
}

func waitFor(t *testing.T, within time.Duration, done func() bool, what string) {
	t.Helper()
	for deadline := time.Now().Add(within); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s within %s", what, within)
		}
	}
}
