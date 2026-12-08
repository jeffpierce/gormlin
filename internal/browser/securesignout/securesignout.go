// Package securesignout retires the secure browsing session when the sign-in it ran under ends: the operator's
// sign-out, a provider change in settings, the ID token's expiry, or a refresh or restore the provider refuses
// (where a revoked grant shows).
//
// A signed-out secure tab is not left showing its page. Each one is replaced, in its own place in the tab strip,
// by a plain tab with a page that says the operator signed out. The secure tabs themselves are closed with the
// secure profile they share, which is the only way their cookies end: a live secure context has no call that
// clears its cookies. A page's "Leave this page?" prompt is answered Leave, because a page must not be able to
// keep a signed-out session alive. No final cookie save runs, a save already under way is joined before the
// sealed jar is removed, and no new secure session starts until the jar is gone, so nothing the ended sign-in
// held is restored by the next one.
//
// The browser's native work is behind Browser; this package owns the order of the steps and the one receipt.
package securesignout

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/home"
)

// Slot is one open secure tab when sign-out began.
type Slot struct {
	TabID  string
	Index  int  // its place in the tab strip then
	Active bool // it was the tab on screen
}

// Session is the live secure session when sign-out began.
type Session struct {
	Generation string
	Slots      []Slot
}

// Browser is what sign-out needs from the secure browser. Every call may run on any goroutine.
type Browser interface {
	// Begin holds new secure sessions off until Finish, fences cookie saves, and has the session's pages' leave
	// prompts answered Leave. It returns the live secure session, if any, with its tabs in strip order.
	Begin(ctx context.Context, reason string) (Session, bool)
	// JoinSaves waits for a cookie save admitted before the fence to settle.
	JoinSaves(ctx context.Context) error
	// Replace opens a plain tab showing url in the secure tab's place and returns its ID. The tab is on screen
	// when the secure tab was.
	Replace(ctx context.Context, slot Slot, url string) (string, error)
	// Retire closes every tab of the session's secure profile and releases the profile, with no final cookie
	// save. It returns how many leave prompts were answered Leave.
	Retire(ctx context.Context, generation string) (forcedLeaves int, err error)
	// ClearJar removes the sealed cookie jar from disk. present says there was one to remove.
	ClearJar(ctx context.Context) (present bool, err error)
	// Finish lets new secure sessions start again.
	Finish()
}

// Result is what one sign-out did.
type Result struct {
	Reason       string
	Operator     bool
	Live         bool // a secure session was open
	Tabs         int  // its open tabs
	Replaced     int  // tabs given the signed-out page in their place
	ForcedLeaves int
	JarPresent   bool
	ReplaceErr   error
	JoinErr      error
	RetireErr    error
	ClearErr     error
}

// Broke reports whether the ended sign-in may still have left something behind or a tab lost its place.
func (r Result) Broke() bool { return r.ReplaceErr != nil || r.RetireErr != nil || r.ClearErr != nil }

// Retirer runs one sign-out at a time.
type Retirer struct {
	mu      sync.Mutex
	browser Browser
	log     *slog.Logger
	// Timeout bounds each native step; the step's own owner keeps it after the bound.
	Timeout time.Duration
}

// New returns a Retirer over browser.
func New(browser Browser, log *slog.Logger) *Retirer {
	if log == nil {
		log = slog.Default()
	}
	return &Retirer{browser: browser, log: log, Timeout: 30 * time.Second}
}

// SignedOut retires the secure session for the sign-in that ended with reason. It logs one receipt: INFO when
// everything held, ERROR naming each part that did not.
func (r *Retirer) SignedOut(reason string, operator bool) Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := Result{Reason: reason, Operator: operator}
	step := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), r.Timeout)
	}
	ctx, cancel := step()
	session, live := r.browser.Begin(ctx, reason)
	cancel()
	defer r.browser.Finish()
	res.Live, res.Tabs = live, len(session.Slots)
	if live {
		// A save that started before the fence settles first, so it cannot write the jar after it is cleared.
		ctx, cancel = step()
		res.JoinErr = r.browser.JoinSaves(ctx)
		cancel()
		// The replacement comes first, so the strip never goes empty and the tab on screen leaves the secure page
		// at once; the secure tab it stands in front of then closes with the profile.
		var failed []error
		for _, slot := range session.Slots {
			ctx, cancel = step()
			if _, err := r.browser.Replace(ctx, slot, home.SecureSignedOutURL); err != nil {
				failed = append(failed, err)
			} else {
				res.Replaced++
			}
			cancel()
		}
		res.ReplaceErr = errors.Join(failed...)
		ctx, cancel = step()
		res.ForcedLeaves, res.RetireErr = r.browser.Retire(ctx, session.Generation)
		cancel()
	}
	// The jar is cleared whether or not a session was open: one saved by an earlier run holds this sign-in's
	// cookies too.
	ctx, cancel = step()
	res.JarPresent, res.ClearErr = r.browser.ClearJar(ctx)
	cancel()
	r.receipt(res, session.Generation)
	return res
}

func (r *Retirer) receipt(res Result, generation string) {
	args := []any{"module", "browser", "receipt", true, "reason", res.Reason, "operator", res.Operator,
		"session_live", res.Live, "session_generation", generation, "tabs", res.Tabs, "replaced", res.Replaced,
		"forced_leave", res.ForcedLeaves, "jar_present", res.JarPresent, "jar_cleared", res.ClearErr == nil}
	if res.JoinErr != nil {
		// Not a failure by itself: the cleared jar refuses a late write.
		args = append(args, "save_join_error", res.JoinErr.Error())
	}
	if !res.Broke() {
		r.log.Info("browser.secure.signed_out", args...)
		return
	}
	var effects []string
	if res.RetireErr != nil {
		args = append(args, "retire_error", res.RetireErr.Error())
		effects = append(effects, "secure_tabs_and_their_cookies_may_still_be_open")
	}
	if res.ClearErr != nil {
		args = append(args, "jar_error", res.ClearErr.Error())
		effects = append(effects, "sealed_jar_still_on_disk")
	}
	if res.ReplaceErr != nil {
		args = append(args, "replace_error", res.ReplaceErr.Error())
		effects = append(effects, "a_closed_secure_tab_has_no_signed_out_page_in_its_place")
	}
	r.log.Error("browser.secure.signed_out", append(args, "effect", effects)...)
}
