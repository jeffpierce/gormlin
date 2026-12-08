package main

import (
	"context"
	"errors"
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/browser/securesignout"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/securejar"
)

func (a secureSignOutBrowser) Cover(ctx context.Context, slot securesignout.Slot, url string) (string, error) {
	b := a.b
	tabID, err := b.createTabWith(ctx, url, false, tabCreateOptions{background: !slot.Active, cause: causeSecureSignedOut})
	if err != nil {
		b.log.Debug("browser.secure.sign_out_cover", "module", string(seam.ModuleBrowser), "step", "open", "error", err)
		return tabID, securesignout.Fail("cover_not_opened", err)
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
		b.log.Debug("browser.secure.sign_out_cover", "module", string(seam.ModuleBrowser), "step", "place", "error", err)
		return tabID, securesignout.Fail("cover_not_placed", err)
	}
	return tabID, nil
}

// Retire closes the signed-out generation with the engine's forced close: the generation was fenced in Begin, so
// retireSecureGeneration retires it forced, and its pages' leave prompts are answered Leave natively.
func (a secureSignOutBrowser) Retire(ctx context.Context, gen string) (int, error) {
	b, s := a.b, &a.b.secure
	s.mu.Lock()
	generation, live := s.generation, s.mode != "" && s.generation.String() == gen
	s.mu.Unlock()
	if !live {
		return a.forced(), nil
	}
	b.answerSecureLeavePrompts()
	// A close already under way (an idle or last-tab close) is upgraded to the forced close by
	// retireSecureGeneration. One that a page declined before the upgrade landed ends its worker; the second round
	// starts a forced one.
	for round := 0; round < 2; round++ {
		done := make(chan struct{})
		b.startBrowserSettlement(func() {
			defer close(done)
			b.retireSecureGeneration(generation, causeSecureSignedOut, false)
		})
		select {
		case <-done:
		case <-ctx.Done():
			return a.forced(), a.retireErr(securesignout.Fail("retire_pending", ctx.Err()))
		}
		retired, err := a.waitRetired(ctx, generation)
		if retired {
			return a.forced(), nil
		}
		if err != nil {
			return a.forced(), a.retireErr(err)
		}
	}
	// A forced retirement is not declined. If the engine says it was, the pages stay hidden and the receipt says so.
	return a.forced(), a.retireErr(securesignout.Fail("declined", errors.New("forced retirement came back declined")))
}

// waitRetired waits for the generation's retirement, or for its worker to stop without it.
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
			return false, securesignout.Fail("retire_pending", ctx.Err())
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

// retireErr keeps a failed Leave answer beside the retirement's cause, as detail.
func (a secureSignOutBrowser) retireErr(err error) error {
	s := &a.b.secure
	s.mu.Lock()
	leaveErr := s.forceLeaveErr
	s.mu.Unlock()
	a.b.log.Debug("browser.secure.sign_out_retire", "module", string(seam.ModuleBrowser), "error", err, "leave_error", leaveErr)
	return err
}

// ClearJar removes the sealed jar. Restore is fenced first (jarClearPending) and stays fenced until the removal is
// confirmed: a removal still running past the step's bound, or failed, leaves the fence up, and the next secure
// session retries it before it reads anything.
func (a secureSignOutBrowser) ClearJar(ctx context.Context) (bool, error) {
	s := &a.b.secure
	s.mu.Lock()
	s.jarClearPending = true
	jar, root := s.jar, s.dataRoot
	// The next sealed session opens the jar again, under a new key.
	s.jar, s.jarOpened, s.jarCause = nil, false, ""
	s.mu.Unlock()
	if root == "" {
		root = a.dataRoot
	}
	type outcome struct {
		present bool
		err     error
	}
	done := make(chan outcome, 1)
	go func() {
		present, err := clearSealedJar(jar, root)
		if err == nil {
			s.mu.Lock()
			s.jarClearPending = false
			s.signalLocked()
			s.mu.Unlock()
		}
		done <- outcome{present, err}
	}()
	select {
	case o := <-done:
		if o.err != nil {
			a.b.log.Debug("browser.secure.sign_out_jar", "module", string(seam.ModuleBrowser), "error", o.err)
		}
		return o.present, o.err
	case <-ctx.Done():
		return true, securesignout.Fail("jar_removal_pending", ctx.Err())
	}
}

// clearSealedJar removes the sealed jar, through the open store when there is one (it publishes under the same lock,
// so no save lands after the removal), or by opening it to remove it. Every failure is typed.
func clearSealedJar(jar secureJarStore, root string) (bool, error) {
	if jar != nil {
		if err := jar.Clear(); err != nil {
			return true, securesignout.Fail("jar_not_removed", err)
		}
		return true, nil
	}
	if root == "" {
		return false, securesignout.Fail("data_folder_unknown", errors.New("the secure data folder is not known"))
	}
	present, err := securejar.Present(root)
	if err == nil && !present {
		return false, nil
	}
	// Discarded without opening: the intent is on disk before the key store is asked for anything, so a failure
	// here still keeps every later start from restoring the jar.
	if err := securejar.Discard(root); err != nil {
		return true, securesignout.Fail("jar_not_removed", err)
	}
	return true, nil
}

// retrySignOutJarClear runs before a secure session reads the jar: a sign-out that could not confirm the jar's
// removal left restore fenced. It reports whether the jar may be read.
func (b *browserWiring) retrySignOutJarClear() bool {
	s := &b.secure
	s.mu.Lock()
	pending, root := s.jarClearPending, s.dataRoot
	s.mu.Unlock()
	if !pending {
		return true
	}
	if _, err := clearSealedJar(nil, root); err != nil {
		b.log.Debug("browser.secure.sign_out_jar_retry", "module", string(seam.ModuleBrowser), "error", err)
		return false
	}
	s.mu.Lock()
	s.jarClearPending = false
	s.signalLocked()
	s.mu.Unlock()
	return true
}

// sealedJarOpenCause is why a sealed jar did not open: a removal a sign-out started and could not finish keeps it
// unread.
func (a secureSignOutBrowser) Show(ctx context.Context, tabID, url string) error {
	b := a.b
	b.mu.Lock()
	tab := b.tabByIDLocked(tabID)
	host := b.adapter
	var key cef.BrowserKey
	if tab != nil {
		key = tab.Key
	}
	b.mu.Unlock()
	if host == nil || !key.Valid() {
		return securesignout.Fail("cover_gone", fmt.Errorf("cover tab not found"))
	}
	if _, err := host.host.NavigateBrowser(ctx, key, url).Wait(ctx); err != nil {
		b.log.Debug("browser.secure.sign_out_show", "module", string(seam.ModuleBrowser), "error", err)
		return securesignout.Fail("outcome_not_shown", err)
	}
	return nil
}

// Finish ends the sign-out. A generation not confirmed closed keeps its pages hidden and no new secure session
// starts until Gormlin restarts; a jar not confirmed removed keeps restore fenced.
func (a secureSignOutBrowser) Finish(retired, cleared bool) {
	s := &a.b.secure
	s.mu.Lock()
	if s.signingOut > 0 {
		s.signingOut--
	}
	if !retired {
		s.signOutUnfinished = true
	}
	if !cleared {
		s.jarClearPending = true
	}
	if s.signingOut == 0 && !s.signOutUnfinished {
		s.hidden = false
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
	return b.secure.signingOut > 0 || b.secure.signOutUnfinished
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
// The engine answers them too for a forced retirement; this covers prompts the shell already holds.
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
