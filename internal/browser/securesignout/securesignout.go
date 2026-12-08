// Package securesignout retires the secure browsing session when the sign-in it ran under ends: the operator's
// sign-out, a provider change, the ID token's expiry, a refresh or restore the provider refuses (where a revoked
// grant shows), or a sealed session that could not be restored at startup.
//
// The secure pages go off screen first. Before anything waits, each one is hidden and can no longer be brought on
// screen, and a plain tab in its place says "Signing out...". Only then is the secure profile closed, and no page
// can keep it open: its "Leave this page?" prompts are answered Leave by the browser engine itself. The cookie jar on
// disk is removed under the same lock a cookie save publishes under, so no save lands after it. Each place shows
// the signed-out page only once the secure pages are confirmed closed. When they are not, it says sign-out did not
// finish and the secure pages stay hidden. When the jar is not confirmed gone, no later secure session restores it.
//
// The browser's native work is behind Browser; this package owns the order of the steps and the one receipt.
package securesignout

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/home"
)

// End is the ended sign-in as the identity authority reports it. It carries a typed cause, never error text or an
// address.
type End struct {
	Cause         string // the cause code
	Operator      bool   // the operator's own sign-out
	Subject       string // the signed-in subject's log reference, "" when none was signed in
	SealedRemoved bool   // the sealed sign-in was removed from disk
}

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
	// Missed: a secure session was still starting and did not settle in time, so this sign-out does not retire it.
	Missed bool
	// HideErr: a secure page or window (a popup or DevTools included) was not confirmed off screen.
	HideErr error
}

// Browser is what sign-out needs from the secure browser. Every call may run on any goroutine.
type Browser interface {
	// Begin holds new secure sessions off, fences cookie saves, and takes every secure page off screen at once:
	// each is hidden and none may be brought on screen again, and every native window of the secure profile,
	// popups and DevTools included, is confirmed off screen. The browser may have done all of this already, at
	// the moment the identity ended (before the authority's storage work); Begin then reports that hide. It
	// returns the live secure session, if any, with its tabs in strip order.
	Begin(ctx context.Context, cause string) (Session, bool)
	// Cover opens a plain tab showing url in the secure tab's place and returns its ID. It is on screen when the
	// secure tab was.
	Cover(ctx context.Context, slot Slot, url string) (string, error)
	// Retire closes every browser of the session's secure profile, popups and DevTools included, and releases the
	// profile with no final cookie save. No page may keep it open. It returns how many leave prompts were answered
	// Leave, and nil only once the profile is confirmed closed.
	Retire(ctx context.Context, generation string) (forcedLeaves int, err error)
	// ClearJar removes the sealed cookie jar from disk, serialized with any cookie save so none publishes after it.
	// present says there was one to remove; nil only once it is confirmed gone or unreadable for good.
	ClearJar(ctx context.Context) (present bool, err error)
	// Show has a cover tab show url.
	Show(ctx context.Context, tabID, url string) error
	// Finish ends the sign-out. retired false keeps the session's secure pages hidden and new secure sessions held;
	// cleared false keeps every later session from restoring the jar until it is confirmed gone.
	Finish(retired, cleared bool)
}

// Result is what one sign-out did.
type Result struct {
	End          End
	Live         bool // a secure session was open
	Missed       bool // a secure session still starting was not retired
	Tabs         int  // its open tabs
	Covered      int  // tabs given a plain page in their place
	Shown        int  // those that now show the outcome page
	ForcedLeaves int
	JarPresent   bool
	HideErr      error // a secure page or window was not confirmed off screen
	CoverErr     error
	RetireErr    error
	ClearErr     error
	ShowErr      error
}

// Failure is a step's failure as a typed cause. The receipt carries the code alone, never the underlying error's
// text, which can hold an address; the browser logs that detail at DEBUG where it happens.
type Failure struct {
	Code string
	Err  error
}

func (f *Failure) Error() string { return f.Code }
func (f *Failure) Unwrap() error { return f.Err }

// Fail returns err as the typed cause code.
func Fail(code string, err error) error { return &Failure{Code: code, Err: err} }

// CauseOf is err's typed cause: each Failure's code in order, or timeout, canceled, or failed for an error the
// browser did not type. Joined errors give each distinct code once, comma-separated.
func CauseOf(err error) string {
	if err == nil {
		return ""
	}
	var codes []string
	seen := map[string]bool{}
	var walk func(error)
	walk = func(e error) {
		if joined, ok := e.(interface{ Unwrap() []error }); ok {
			for _, inner := range joined.Unwrap() {
				walk(inner)
			}
			return
		}
		code := "failed"
		var f *Failure
		switch {
		case errors.As(e, &f):
			code = f.Code
		case errors.Is(e, context.DeadlineExceeded):
			code = "timeout"
		case errors.Is(e, context.Canceled):
			code = "canceled"
		}
		if !seen[code] {
			seen[code] = true
			codes = append(codes, code)
		}
	}
	walk(err)
	return strings.Join(codes, ",")
}

// Retired reports whether no secure page of the ended session may still be open.
func (r Result) Retired() bool { return r.RetireErr == nil && !r.Missed }

// Broke reports whether the ended sign-in may still have left something behind, or a place in the strip does not
// say what happened.
func (r Result) Broke() bool {
	return !r.Retired() || r.HideErr != nil || r.ClearErr != nil || r.CoverErr != nil || r.ShowErr != nil
}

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

// SignedOut retires the secure session for the sign-in that ended. It logs the one receipt of the end: INFO when
// everything held, ERROR naming each part that did not.
func (r *Retirer) SignedOut(end End) Result {
	r.mu.Lock()
	defer r.mu.Unlock()
	res := Result{End: end}
	step := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), r.Timeout)
	}
	ctx, cancel := step()
	session, live := r.browser.Begin(ctx, end.Cause)
	cancel()
	res.Live, res.Missed, res.Tabs, res.HideErr = live, session.Missed, len(session.Slots), session.HideErr
	var covers []string
	if live {
		// The secure pages are already off screen (Begin). Each place says "Signing out..." until they are
		// confirmed closed, so nothing claims the page closed before it has.
		var failed []error
		for _, slot := range session.Slots {
			ctx, cancel = step()
			id, err := r.browser.Cover(ctx, slot, home.SecureSigningOutURL)
			cancel()
			if err != nil {
				failed = append(failed, err)
				continue
			}
			covers = append(covers, id)
		}
		res.Covered, res.CoverErr = len(covers), errors.Join(failed...)
		ctx, cancel = step()
		res.ForcedLeaves, res.RetireErr = r.browser.Retire(ctx, session.Generation)
		cancel()
	}
	// The jar is cleared whether or not a session was open: one saved by an earlier run holds this sign-in's
	// cookies too.
	ctx, cancel = step()
	res.JarPresent, res.ClearErr = r.browser.ClearJar(ctx)
	cancel()
	outcome := home.SecureSignedOutURL
	if !res.Retired() {
		outcome = home.SecureSignOutFailedURL
	}
	var failed []error
	for _, id := range covers {
		ctx, cancel = step()
		if err := r.browser.Show(ctx, id, outcome); err != nil {
			failed = append(failed, err)
		} else {
			res.Shown++
		}
		cancel()
	}
	res.ShowErr = errors.Join(failed...)
	r.browser.Finish(res.Retired(), res.ClearErr == nil)
	r.receipt(res, session.Generation)
	return res
}

func (r *Retirer) receipt(res Result, generation string) {
	args := []any{"module", "browser", "receipt", true, "cause", res.End.Cause, "operator", res.End.Operator,
		"subject", res.End.Subject, "sealed_session_removed", res.End.SealedRemoved, "session_live", res.Live,
		"session_generation", generation, "tabs", res.Tabs, "covered", res.Covered, "shown", res.Shown,
		"forced_leave", res.ForcedLeaves, "retired", res.Retired(), "jar_present", res.JarPresent,
		"jar_cleared", res.ClearErr == nil}
	if !res.Broke() {
		r.log.Info("browser.secure.signed_out", args...)
		return
	}
	var effects []string
	if res.Missed {
		effects = append(effects, "a_secure_session_still_starting_was_not_retired")
	}
	if res.HideErr != nil {
		args = append(args, "hide_cause", CauseOf(res.HideErr))
		effects = append(effects, "a_secure_window_not_confirmed_hidden")
	}
	if res.RetireErr != nil {
		args = append(args, "retire_cause", CauseOf(res.RetireErr))
		effects = append(effects, "secure_pages_not_confirmed_closed_and_kept_hidden")
	}
	if res.ClearErr != nil {
		args = append(args, "jar_cause", CauseOf(res.ClearErr))
		effects = append(effects, "sealed_jar_not_confirmed_removed_and_not_restored")
	}
	if res.CoverErr != nil {
		args = append(args, "cover_cause", CauseOf(res.CoverErr))
		effects = append(effects, "a_secure_tab_has_no_plain_page_in_its_place")
	}
	if res.ShowErr != nil {
		args = append(args, "show_cause", CauseOf(res.ShowErr))
		effects = append(effects, "a_place_does_not_show_the_sign_out_outcome")
	}
	r.log.Error("browser.secure.signed_out", append(args, "effect", effects)...)
}
