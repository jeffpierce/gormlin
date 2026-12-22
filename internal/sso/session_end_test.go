package sso

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type endRecorder struct {
	mu   sync.Mutex
	ends []SessionEnd
}

func (r *endRecorder) record(e SessionEnd) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ends = append(r.ends, e)
}

func (r *endRecorder) list() []SessionEnd {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]SessionEnd(nil), r.ends...)
}

// The secure browser retires what a session opened when it ends, so every path that ends the signed-in state
// must say so: the operator's sign-out, a provider change in settings, and a refresh the provider refuses (where a
// revoked grant shows).
func TestEverySessionEndIsReported(t *testing.T) {
	t.Run("operator", func(t *testing.T) {
		r := newFlowRig(t)
		ends := &endRecorder{}
		r.a.SetSessionEndSink(ends.record)
		r.signIn(t)
		r.a.SignOut(context.Background(), "operator")
		if got := ends.list(); len(got) != 1 || got[0].Cause != EndOperator || !got[0].Operator || len(got[0].Subject) != 12 || !got[0].SealedRemoved {
			t.Fatalf("session ends %+v", got)
		}
		// A secure tab opened after the sign-out reaches nothing in reach until the operator signs in again.
		if d := r.a.Decide("https://claims.example.test"); d.Allowed || d.Cause != CauseSignedOut {
			t.Fatalf("after sign-out: %+v", d)
		}
	})
	t.Run("operator while signed out", func(t *testing.T) {
		// A secure tab may still hold the provider's own sign-in page and its cookies; the operator's sign-out
		// retires it even with no session.
		r := newFlowRig(t)
		ends := &endRecorder{}
		r.a.SetSessionEndSink(ends.record)
		r.a.SignOut(context.Background(), "operator")
		if got := ends.list(); len(got) != 1 || !got[0].Operator {
			t.Fatalf("session ends %+v", got)
		}
	})
	t.Run("refused refresh", func(t *testing.T) {
		r := newFlowRig(t)
		ends := &endRecorder{}
		r.a.SetSessionEndSink(ends.record)
		r.signIn(t)
		r.f.mu.Lock()
		r.f.tokenStatus = http.StatusBadRequest
		r.f.mu.Unlock()
		r.a.mu.Lock()
		gen := r.a.gen
		r.a.mu.Unlock()
		r.a.refresh(gen)
		got := ends.list()
		// A typed cause, never the provider's error text (which can carry its address).
		if len(got) != 1 || got[0].Operator || got[0].Cause != EndRefreshRefused || !got[0].SealedRemoved {
			t.Fatalf("session ends %+v", got)
		}
	})
	t.Run("provider changed", func(t *testing.T) {
		r := newFlowRig(t)
		ends := &endRecorder{}
		r.a.SetSessionEndSink(ends.record)
		r.signIn(t)
		settings := r.a.View("").Settings
		settings.SSO.ClientID = "another-client"
		if err := r.a.Save(context.Background(), settings); err != nil {
			t.Fatal(err)
		}
		got := ends.list()
		if len(got) != 1 || got[0].Cause != EndConfigChanged || got[0].Operator {
			t.Fatalf("session ends %+v", got)
		}
	})
}

// Timers do not count time a machine sleeps, so the refresh can come long after the ID token expired. The session
// must still end at expiry, by the wall clock, and say so: the reach gate already refuses an expired session, and
// the secure browser needs the end to retire the tabs it opened. The sealed refresh token stays for a restart.
func TestExpiredSessionEndsByTheWallClock(t *testing.T) {
	defer func(every time.Duration) { expiryCheckEvery = every }(expiryCheckEvery)
	expiryCheckEvery = 5 * time.Millisecond
	var skew atomic.Int64
	r := newFlowRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	log := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.a = New(Config{Store: NewStore(r.sec, log), Vault: r.vault, Lifetime: ctx, Log: log,
		Now:  func() time.Time { return time.Now().Add(time.Duration(skew.Load())) },
		Open: func(_ context.Context, url string) error { go r.browse(url); return nil }})
	ends := &endRecorder{}
	r.a.SetSessionEndSink(ends.record)
	r.signIn(t)
	r.a.mu.Lock()
	r.a.stopTimerLocked() // the sleeping machine's refresh never ran
	r.a.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	if got := ends.list(); len(got) != 0 {
		t.Fatalf("a live session ended: %+v", got)
	}
	skew.Store(int64(2 * time.Hour)) // the machine woke two hours later
	waitFor(t, func() bool { return len(ends.list()) == 1 })
	if got := ends.list()[0]; got.Cause != EndSessionExpired || got.Operator || got.SealedRemoved {
		t.Fatalf("session end %+v", got)
	}
	view := r.a.View("").Session
	if view.State != StateSignedOut || view.Cause != CauseSessionExpired {
		t.Fatalf("after expiry: %+v", view)
	}
	if r.vault.plain == nil {
		t.Fatal("expiry removed the sealed refresh token")
	}
}
