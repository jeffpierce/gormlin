package main

import (
	"context"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/home"
	"github.com/jeffpierce/gormlin/internal/browser/origin"
	"github.com/jeffpierce/gormlin/internal/browser/securecapture"
	"github.com/jeffpierce/gormlin/internal/browser/securesignout"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

const (
	secureBlockPageURL      = "gormlin://home/secure-blocked/"
	secureDownloadsOffText  = "Downloads are off in secure tabs"
	secureReachUnrestricted = "Reach: unrestricted (SSO not configured)"
	secureReachUnwired      = "secure_reach_unwired"
)

// secureState is what the browser keeps about its secure tabs beyond each tab's
// Secure flag. mu protects short state claims only; no native/callback wait
// holds it. Never take b.mu while holding mu.
type secureState struct {
	dataRoot  string
	jarOpened bool   // the sealed jar was opened, or failed to open, this process
	jarCause  string // why there is no jar, when there is none

	mu                   sync.Mutex
	mode                 string // the live session's mode, "" between sessions
	generation           cef.SecureGeneration
	savingGeneration     cef.SecureGeneration
	savingLoopDone       chan struct{}
	profile              *cef.ProfileLease
	starting             bool
	creating             int
	retiring             bool
	retirementWorker     bool
	retirement           *cef.ProfileRetireTicket
	retirementSave       *secureCookieSave
	retirementPolicyDone bool
	idleWatchGeneration  cef.SecureGeneration
	idleWatchDone        chan struct{}
	saveFinalizing       bool // set only after native transfer; fences all later policy-save admission
	changed              chan struct{}
	importTicket         *cef.CookieImportTicket
	save                 *secureCookieSave
	saveStatus           seam.BrowserSecureSaveStatus
	jar                  secureJarStore // nil until opened, and when the sealed jar is unavailable
	cookies              string         // "" between sessions, then sealed, memory_only or incognito
	cookiesCause         string
	notice               *seam.BrowserSecureNotice
	captureMu            sync.Mutex // serializes capture-exclusion changes (browsersecure_capture.go)
	captureOn            bool       // last applied exclusion
	captureSet           bool       // an exclusion change has been applied at least once
	// Sign-out (browsersecure_signout.go). signOut is set once, before the SSO authority starts.
	signOut           *securesignout.Retirer
	signingOut        int                  // sign-outs under way: no secure session starts, leave prompts answer Leave
	discardGeneration cef.SecureGeneration // a signed-out generation: its retirement saves no cookies
	forcedLeaves      int                  // leave prompts answered Leave in the current sign-out
	forceLeaveErr     error                // the first Leave answer that failed in it
	hidden            bool                 // secure pages are off screen and may not be presented (secureHiddenLocked)
	earlyHides        []*secureEarlyHide   // hides started at an identity change, one per sign-out to come (FIFO)
	signOutUnfinished bool                 // a signed-out generation was not confirmed closed: held until restart
	jarClearPending   bool                 // a sign-out did not confirm the jar's removal: no session restores it
	// captureText holds the exclusion until the shell reports that no secure
	// page's dialog text is left on screen (browsersecure_capture.go).
	captureText securecapture.TextAck
}

// secureReachStateReporter is the optional extension a secureReach gives the
// shell its own reach line (the SSO leaf's signed-in state).
type secureReachStateReporter interface {
	SecureReachState() (reach, cause, label string)
}

// secureLogURL is the one place a tab URL becomes a log value: a secure tab's
// URL is reduced to its origin, any other keeps its redacted path.
func secureLogURL(secure bool, raw string) string {
	if secure {
		return origin.Of(raw)
	}
	return shell.RedactNavigationURL(raw)
}

// tabSecure reports whether handle is a live secure tab (handleSecure,
// browsersecure_guard.go, is the one predicate).
func (b *browserWiring) tabSecure(handle cef.Handle) bool {
	secure, _ := b.handleSecure(handle)
	return secure
}

// tabSecureByID reports whether the tab with this ID, open or recently
// closed, is a secure tab.
func (b *browserWiring) tabSecureByID(tabID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tab := range b.tabs {
		if tab.ID == tabID {
			return tab.Secure
		}
	}
	for _, tab := range b.closedTabs {
		if tab.ID == tabID {
			return tab.Secure
		}
	}
	return false
}

func (b *browserWiring) secureReachLine() (reach, cause, label string) {
	if b.secureReach == nil {
		return "none", secureReachUnwired, "Reach: none (secure browsing could not start its site check)"
	}
	if r, ok := b.secureReach.(secureReachStateReporter); ok {
		return r.SecureReachState()
	}
	return "gated", "", "Reach: limited by SSO"
}

// secureStatus is the secure part of the posted browser state.
func (b *browserWiring) secureStatus() *seam.BrowserSecureStatus {
	reach, cause, label := b.secureReachLine()
	s := &b.secure
	s.mu.Lock()
	defer s.mu.Unlock()
	status := &seam.BrowserSecureStatus{Reach: reach, ReachCause: cause, ReachLabel: label, Cookies: s.cookies}
	save := s.saveStatus
	status.Save = &save
	switch s.cookies {
	case "":
		status.Cookies = "pending"
	case "memory_only":
		status.CookiesLabel = secureCookiesMemoryOnly(s.cookiesCause)
	case secureModeIncognito:
		status.CookiesLabel = secureIncognitoLabel
	}
	if s.notice != nil {
		notice := *s.notice
		status.Notice = &notice
	}
	return status
}

func (b *browserWiring) postSecureNotice(code, message string, handle cef.Handle) {
	b.mu.Lock()
	tabID := ""
	if tab := b.tabs[handle]; tab != nil {
		tabID = tab.ID
	}
	b.mu.Unlock()
	b.secure.mu.Lock()
	b.secure.notice = &seam.BrowserSecureNotice{ID: string(seam.NewOpaqueID()), Code: code, Message: message, TabID: tabID}
	b.secure.mu.Unlock()
	b.postState()
}

// startSecureBrowsing installs the reach gate (read at each decision, so an SSO
// leaf wired later is honored). The sealed jar opens at the first sealed
// session (loadSealedCookies), never at boot.
func (b *browserWiring) startSecureBrowsing(host *cef.Host, dataRoot string) {
	host.SetSecureCaptureObserver(func(c securecapture.Change) { go b.observeSecureCapture(c) })
	host.SetSecureNavigationGate(func(o string) (bool, string) {
		if b.secureReach == nil { // a wiring defect, never unrestricted reach (CONTRACT: fail closed)
			b.log.Error("browser.secure.reach_unwired", "module", string(seam.ModuleBrowser), "receipt", true,
				"origin", o, "cause", secureReachUnwired, "effect", "navigation_refused")
			return false, secureReachUnwired
		}
		return b.secureReach.AllowSecureNavigation(o)
	})
	b.secure.mu.Lock()
	b.secure.dataRoot = dataRoot
	b.secure.mu.Unlock()
}

// logSecureTabCreated is the creation receipt of every secure tab.
func (b *browserWiring) logSecureTabCreated(tabID string, handle cef.Handle, cause string) {
	reach, reachCause, _ := b.secureReachLine()
	b.secure.mu.Lock()
	mode, generation, cookies := b.secure.mode, b.secure.generation, b.secure.cookies
	b.secure.mu.Unlock()
	b.log.Info("browser.secure.tab_created", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", tabID, "native_handle", handle, "cause", cause, "reach", reach, "reach_cause", reachCause,
		"session_mode", mode, "session_generation", generation.String(), "cookies", cookies)
}

// observeSecureRefusal shows the operator a refusal the native layer already
// receipted: the downloads notice, or the block page for a refused origin.
func (b *browserWiring) observeSecureRefusal(ev cef.Event) {
	r := ev.SecureRefusal
	if r.Code == "secure_tab_download_refused" {
		b.postSecureNotice(r.Code, secureDownloadsOffText, ev.Handle)
		return
	}
	message := "Blocked in secure tab: " + home.SecureBlockReason(r.Code)
	if r.Origin != "" && r.Origin != origin.Unreadable {
		message = "Blocked in secure tab: " + r.Origin + ". " + home.SecureBlockReason(r.Code)
	}
	b.postSecureNotice(r.Code, message, ev.Handle) // the code stays in the notice's Code and the native receipt
	if r.Popup || b.adapter == nil {
		return // a popup frame stays on its last page; the tab itself did not navigate
	}
	work, finish, err := b.beginOrdinaryDriver(context.Background())
	if err != nil {
		return
	}
	key := ev.Key
	b.mu.Lock()
	tab := b.tabs[ev.Handle]
	live := tab != nil && key.Valid() && tab.Key == key
	host := b.adapter.host
	b.mu.Unlock()
	if !live {
		finish()
		return
	}
	b.startBrowserSettlement(func() {
		defer finish()
		ctx, cancel := context.WithTimeout(work, 10*time.Second)
		defer cancel()
		ticket := host.NavigateBrowser(ctx, key, secureBlockPageURL+r.Code)
		_, err := ticket.Wait(ctx)
		if ctx.Err() != nil {
			_, err = ticket.Wait(context.Background())
		} // settlement only; no new effect
		b.log.Info("browser.secure.block_page", "module", string(seam.ModuleBrowser), "receipt", true,
			"native_handle", ev.Handle, "origin", r.Origin, "cause", r.Code, "shown", err == nil, "error", err)
	})
}
