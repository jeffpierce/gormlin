package main

import (
	"context"
	"errors"
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securesignout"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/securejar"
	"github.com/jeffpierce/gormlin/internal/sso"
)

const (
	causeSecureSignedOut      = "secure_signed_out"
	causeSecureSignOutPending = "secure_sign_out_pending"
)

// discardedSecureCookieSave stands for the final cookie save a signed-out session's retirement does not run.
func discardedSecureCookieSave(generation cef.SecureGeneration) *secureCookieSave {
	return &secureCookieSave{changed: make(chan struct{}), observation: secureCookieSaveObservation{
		Generation: generation, State: "discarded", Settled: true, Native: cef.NativeRetired}}
}

// secureSessionEnded is the SSO authority's session-end sink. It must not block the authority, so the retirement
// runs on its own settlement; securesignout runs one sign-out at a time.
func (b *browserWiring) secureSessionEnded(end sso.SessionEnd) {
	r := b.secure.signOut
	if r == nil {
		return
	}
	b.startBrowserSettlement(func() { r.SignedOut(end.Reason, end.Operator) })
}

// secureSignOutBrowser is the secure browser as securesignout sees it.
type secureSignOutBrowser struct {
	b        *browserWiring
	dataRoot string // the sealed jar's root even before the browser starts
}

func (a secureSignOutBrowser) Begin(ctx context.Context, _ string) (securesignout.Session, bool) {
	b, s := a.b, &a.b.secure
	s.mu.Lock()
	s.signingOut++
	s.forcedLeaves, s.forceLeaveErr = 0, nil
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	s.signalLocked()
	// A session still starting is let finish, so it is the generation this sign-out retires. No new one starts
	// while signingOut holds (beginSecureSession).
	for s.starting && ctx.Err() == nil {
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-changed:
		}
		s.mu.Lock()
	}
	starting := s.starting
	s.mu.Unlock()
	if starting {
		b.log.Warn("browser.secure.sign_out_session_starting", "module", string(seam.ModuleBrowser), "receipt", true,
			"cause", ctx.Err(), "effect", "a_secure_session_still_starting_is_not_retired_by_this_sign_out")
	}
	// b.mu is never taken under secure.mu: sample the strip first.
	b.mu.Lock()
	var slots []securesignout.Slot
	for i, handle := range b.tabOrder {
		if tab := b.tabs[handle]; tab != nil && tab.Secure {
			slots = append(slots, securesignout.Slot{TabID: tab.ID, Index: i, Active: handle == b.activeHandle})
		}
	}
	b.mu.Unlock()
	s.mu.Lock()
	live := s.mode != "" && s.generation.Valid()
	session := securesignout.Session{Generation: s.generation.String(), Slots: slots}
	if live {
		// From here no cookie save is admitted for this generation, and its retirement saves nothing.
		s.discardGeneration = s.generation
		s.saveFinalizing = true
		s.saveStatus.Retryable = false
		s.signalLocked()
	}
	s.mu.Unlock()
	if !live {
		return securesignout.Session{}, false
	}
	b.postSecurePersistenceState()
	return session, true
}

func (a secureSignOutBrowser) JoinSaves(ctx context.Context) error {
	s := &a.b.secure
	s.mu.Lock()
	save := s.save
	s.mu.Unlock()
	if save == nil {
		return nil
	}
	if _, err := save.Wait(ctx); ctx.Err() != nil {
		return fmt.Errorf("cookie save still writing: %w", ctx.Err())
	} else if err != nil {
		a.b.log.Debug("browser.secure.sign_out_joined_failed_save", "module", string(seam.ModuleBrowser), "error", err)
	}
	return nil
}

func (a secureSignOutBrowser) Replace(ctx context.Context, slot securesignout.Slot, url string) (string, error) {
	b := a.b
	tabID, err := b.createTabWith(ctx, url, false, tabCreateOptions{background: !slot.Active, cause: causeSecureSignedOut})
	if err != nil {
		return tabID, fmt.Errorf("signed-out tab not opened: %w", err)
	}
	b.mu.Lock()
	at := -1
	for i, handle := range b.tabOrder {
		if tab := b.tabs[handle]; tab != nil && tab.ID == slot.TabID {
			at = i
			break
		}
	}
	last := len(b.tabOrder) - 1
	b.mu.Unlock()
	if at < 0 {
		at = slot.Index
	}
	at = min(at, last)
	if err := b.moveTabContext(ctx, tabID, at); err != nil {
		return tabID, fmt.Errorf("signed-out tab opened but not placed: %w", err)
	}
	return tabID, nil
}

func (a secureSignOutBrowser) Retire(ctx context.Context, gen string) (int, error) {
	b, s := a.b, &a.b.secure
	s.mu.Lock()
	generation, live := s.generation, s.mode != "" && s.generation.String() == gen
	s.mu.Unlock()
	if !live {
		return a.forced(), nil
	}
	for attempt := 1; attempt <= 2; attempt++ {
		b.answerSecureLeavePrompts()
		done := make(chan struct{})
		b.startBrowserSettlement(func() {
			defer close(done)
			b.retireSecureGeneration(generation, causeSecureSignedOut, false)
		})
		select {
		case <-done:
		case <-ctx.Done():
			return a.forced(), a.retireErr(fmt.Errorf("secure profile retirement still pending: %w", ctx.Err()))
		}
		retired, err := a.waitRetired(ctx, generation)
		if retired {
			return a.forced(), nil
		}
		if err != nil {
			return a.forced(), a.retireErr(err)
		}
		// Declined: a page's prompt came back Stay before Leave reached it. Ask once more.
	}
	return a.forced(), a.retireErr(errors.New("a secure page declined close twice"))
}

// waitRetired waits for the generation's retirement, or for its worker to stop without it (declined).
func (a secureSignOutBrowser) waitRetired(ctx context.Context, generation cef.SecureGeneration) (bool, error) {
	s := &a.b.secure
	for {
		s.mu.Lock()
		retired := s.generation != generation || s.mode == ""
		worker := s.retirementWorker
		changed := s.changed
		s.mu.Unlock()
		if retired {
			return true, nil
		}
		if !worker {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("secure profile retirement still pending: %w", ctx.Err())
		case <-changed:
		}
	}
}

func (a secureSignOutBrowser) forced() int {
	s := &a.b.secure
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forcedLeaves
}

// retireErr keeps a failed Leave answer as the cause it is.
func (a secureSignOutBrowser) retireErr(err error) error {
	s := &a.b.secure
	s.mu.Lock()
	leaveErr := s.forceLeaveErr
	s.mu.Unlock()
	if leaveErr != nil {
		return fmt.Errorf("%w (a leave prompt was not answered: %v)", err, leaveErr)
	}
	return err
}

func (a secureSignOutBrowser) ClearJar(context.Context) (bool, error) {
	s := &a.b.secure
	s.mu.Lock()
	jar, root := s.jar, s.dataRoot
	// The next sealed session opens the jar again, under a new key.
	s.jar, s.jarOpened, s.jarCause = nil, false, ""
	s.mu.Unlock()
	if jar != nil {
		return true, jar.Clear()
	}
	if root == "" {
		root = a.dataRoot
	}
	if root == "" {
		return false, errors.New("the secure data folder is not known")
	}
	present, err := securejar.Present(root)
	if err != nil || !present {
		return present, err
	}
	opened, err := openSealedJar(root)
	if err != nil {
		return true, fmt.Errorf("sealed jar not opened to clear it: %w", err)
	}
	return true, opened.Clear()
}

func (a secureSignOutBrowser) Finish() {
	s := &a.b.secure
	s.mu.Lock()
	if s.signingOut > 0 {
		s.signingOut--
	}
	s.signalLocked()
	s.mu.Unlock()
	a.b.postSecurePersistenceState()
}

// secureSignOutForcesLeave says a sign-out is retiring the secure session: its pages' leave prompts are answered
// Leave, never shown.
func (b *browserWiring) secureSignOutForcesLeave() bool {
	b.secure.mu.Lock()
	defer b.secure.mu.Unlock()
	return b.secure.signingOut > 0
}

// forceSecureLeave answers a secure page's leave prompt Leave during sign-out. The sign-out receipt counts them.
func (b *browserWiring) forceSecureLeave(dialogID uint64, handle cef.Handle) {
	err := b.respondJSDialog(dialogID, true, "")
	s := &b.secure
	s.mu.Lock()
	if err == nil {
		s.forcedLeaves++
	} else if s.forceLeaveErr == nil {
		s.forceLeaveErr = err
	}
	s.mu.Unlock()
	b.log.Debug("browser.secure.sign_out_leave", "module", string(seam.ModuleBrowser), "dialog_id", dialogID,
		"native_handle", handle, "error", err)
}

// answerSecureLeavePrompts answers Leave to the secure pages' leave prompts already waiting when sign-out began.
func (b *browserWiring) answerSecureLeavePrompts() {
	b.mu.Lock()
	var waiting []string
	for _, d := range b.pageAccess.dialogs {
		if d.secure && d.dialog.Kind == seam.BrowserJSDialogBeforeUnload {
			waiting = append(waiting, d.dialog.ID)
		}
	}
	b.mu.Unlock()
	for _, id := range waiting {
		_, _, err := b.answerJSDialog(id, true, "", "sign_out")
		s := &b.secure
		s.mu.Lock()
		if err == nil {
			s.forcedLeaves++
		} else if s.forceLeaveErr == nil {
			s.forceLeaveErr = err
		}
		s.mu.Unlock()
	}
}
