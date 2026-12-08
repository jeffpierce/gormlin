package sso

import (
	"time"
)

// SessionEnd says that the signed-in state ended and why. Every path that ends it reports one: the operator's
// sign-out, a settings change, a refresh or restore the provider refused (where a revoked grant shows), and the ID
// token's expiry. The secure browser retires what the ended session opened (its tabs, cookies and sealed jar).
type SessionEnd struct {
	// Reason is the end's cause code: "operator", "config_changed", CauseSessionExpired, or the refresh or restore
	// failure ("refresh_failed: ...", "restore_failed").
	Reason string
	// Operator is true for the operator's own sign-out.
	Operator bool
}

type sessionEndBox struct{ fn func(SessionEnd) }

// SetSessionEndSink gives the authority the function told of every session end. It runs on the goroutine that
// ended the session, after the authority's state already shows it, with no authority lock held; it must not block.
func (a *Authority) SetSessionEndSink(fn func(SessionEnd)) {
	a.endSink.Store(&sessionEndBox{fn: fn})
}

func (a *Authority) sessionEnded(end SessionEnd) {
	if box := a.endSink.Load(); box != nil && box.fn != nil {
		box.fn(end)
	}
}

// expiryCheckEvery is how often a live session's ID-token expiry is read against the wall clock. Timers do not
// count time a machine sleeps, so the refresh timer can fire long after the token expired; this check ends such a
// session within one interval of the machine waking.
var expiryCheckEvery = 30 * time.Second

// watchExpiry ends the session at gen once its ID token has expired by the wall clock. It stops when that session
// is replaced or ended, or the authority's lifetime ends. A refresh replaces the session (and its watcher) first in
// the ordinary case; this catches the expiry no refresh reached.
func (a *Authority) watchExpiry(gen uint64, expiry time.Time) {
	ticker := time.NewTicker(expiryCheckEvery)
	defer ticker.Stop()
	for {
		select {
		case <-a.cfg.Lifetime.Done():
			return
		case <-ticker.C:
		}
		a.mu.Lock()
		live := a.gen == gen && a.session != nil
		a.mu.Unlock()
		if !live {
			return
		}
		if !a.now().Before(expiry) {
			// The sealed refresh token stays: a restart may still renew it, and the provider decides then.
			a.endSession(gen, CauseSessionExpired, false)
			return
		}
	}
}
