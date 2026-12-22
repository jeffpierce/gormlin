package main

import (
	"context"
	"fmt"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

// Closing a tab asks its page first, as Chrome does. The close is requested and
// the call returns: the page's beforeunload may ask the person (Leave this
// page?), who may Stay. The tab leaves the strip only when its browser reports
// BeforeClose (routeBeforeClose, or the close acknowledgement watched here), and
// a Stay keeps it, logged as a declined close. Nothing here waits for the
// person, holds presentationMu across the request, or blocks the bridge lane
// or the event fan-out that must deliver the person's answer.

// toolTabCloseWait bounds how long an agent's close_tab waits to report what
// the page did: closed, asked the person, or nothing observed yet.
const toolTabCloseWait = 5 * time.Second

// tabCloseRequest is one close the page was asked for. Guarded by b.mu; the
// channels are closed once each, under b.mu.
type tabCloseRequest struct {
	key          cef.BrowserKey
	ticket       *cef.CloseTicket
	purpose      tabClosePurpose
	closeID      seam.OpaqueID
	tabID        string
	source       string // who closed it: operator_close or agent_request
	asked        time.Time
	prompted     chan struct{} // the page asks the person before it closes
	declined     chan struct{} // the person chose Stay
	closed       chan struct{} // the close was observed
	failed       chan struct{} // definite native refusal before effect, not Stay
	failure      error
	terminal     bool
	promptRaised bool
}

func (b *browserWiring) requestTabClose(ctx context.Context, host *cef.Host, handle cef.Handle, tabID string, wasActive bool) error {
	_, err := b.requestTabClosePurpose(ctx, host, handle, tabID, wasActive, tabClosePage)
	return err
}

func (b *browserWiring) requestTabClosePurpose(ctx context.Context, host *cef.Host, handle cef.Handle, tabID string, wasActive bool, purpose tabClosePurpose) (*tabCloseRequest, error) {
	source := operationCause(ctx, "operator_close")
	key, ok := host.BrowserKey(handle)
	if !ok || !key.Valid() {
		return nil, fmt.Errorf("browser close target identity is unavailable")
	}
	b.mu.Lock()
	tab := b.tabs[handle]
	if tab == nil || tab.ID != tabID || (tab.Key.Valid() && tab.Key != key) {
		b.mu.Unlock()
		return nil, fmt.Errorf("browser close target changed")
	}
	tab.Key = key
	if existing := b.tabCloses[handle]; existing != nil && existing.key == key && !existing.terminal {
		b.mu.Unlock()
		b.answerWithheldDialogs(handle)
		return existing, nil
	}
	if b.tabCloses == nil {
		b.tabCloses = make(map[cef.Handle]*tabCloseRequest)
	}
	req := &tabCloseRequest{closeID: seam.NewOpaqueID(), tabID: tabID, source: source, asked: time.Now(),
		key: key, purpose: purpose, prompted: make(chan struct{}), declined: make(chan struct{}), closed: make(chan struct{}), failed: make(chan struct{})}
	b.tabCloses[handle] = req
	b.mu.Unlock()
	b.answerWithheldDialogs(handle)
	nativePurpose := cef.CloseVisible
	if purpose == tabCloseBlankAppPopup {
		nativePurpose = cef.CloseBlankAppPopup
	}
	// Install identity/purpose before native dispatch: a synchronous result must
	// not beat the only terminal no-reopen owner into the application.
	req.ticket = host.CloseBrowser(ctx, key, nativePurpose)
	o, _ := req.ticket.Observe()
	if o.Error != nil && !o.Requested && !o.EffectStarted && !o.Closed {
		b.failTabClose(req, o.Error)
		return req, o.Error
	}
	b.log.Info("browser tab close requested", "module", string(seam.ModuleBrowser), "receipt", true,
		"close_id", req.closeID, "tab_id", tabID, "native_handle", handle, "was_active", wasActive, "source", source,
		"decision", "page_asked", "next", "tab_closes_when_the_page_agrees")
	b.startBrowserSettlement(func() { b.watchTabClose(req) })
	return req, nil
}

// watchTabClose finishes the close from the host's acknowledgement, which does
// not depend on the event fan-out delivering BeforeClose, and stops on Stay.
func (b *browserWiring) watchTabClose(req *tabCloseRequest) {
	retired := b.browserRetirementSignal()
	for {
		o, changed := req.ticket.Observe()
		if o.Closed {
			b.finishTabCloseKey(req.key, "close_ack")
			return
		}
		if o.Declined {
			b.declineTabClose(req, "native_matching_stay")
			return
		}
		if o.Error != nil && !o.Requested && !o.EffectStarted {
			b.failTabClose(req, o.Error)
			return
		}
		select {
		case <-changed:
		case <-retired:
			if b.adapter.host.BrowserClosed(req.key) {
				b.finishTabCloseKey(req.key, "host_retired_exact_key")
			} else {
				b.log.Warn("browser close observer ended without exact key witness", "module", "browser", "browser_key", req.key.String(), "outcome", "not_confirmed")
			}
			return
		}
	}
}

// finishTabClose applies an observed close: the one idempotent tab-state
// transition, then the request's receipt.
func (b *browserWiring) finishTabCloseKey(key cef.BrowserKey, source string) {
	handle := key.Handle()
	b.presentationMu.Lock()
	reconciled, presentationErr := b.reconcileClosedTabExactLocked(handle, key, source)
	b.presentationMu.Unlock()
	if reconciled {
		b.postState()
		if !b.browserWindowTearingDown() && !b.sessionSaveFenced() {
			b.saveLibrary()
			b.restoreFinalTabIfNone(handle, source)
		}
	}
	b.settleTabCloseKey(key, source, reconciled, presentationErr)
}

// settleTabClose ends the close request for handle, if one was made, once its
// close was observed. reconciled is false when another path got there first or
// a quit keeps the tab session.
func (b *browserWiring) settleTabCloseKey(key cef.BrowserKey, source string, reconciled bool, presentationErr error) {
	handle := key.Handle()
	b.mu.Lock()
	req := b.tabCloses[handle]
	if req != nil && req.key == key {
		delete(b.tabCloses, handle)
		close(req.closed)
	} else {
		req = nil
	}
	b.mu.Unlock()
	if req == nil {
		return
	}
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "close_id", req.closeID, "tab_id", req.tabID,
		"native_handle", handle, "source", source, "requested_by", req.source, "prompted", req.promptRaised,
		"waited_ms", time.Since(req.asked).Milliseconds(), "reconciled", reconciled}
	if presentationErr != nil {
		b.log.Warn("browser tab close observed", append(args, "error", presentationErr, "effect", "surviving_tab_not_shown")...)
		return
	}
	b.log.Info("browser tab close observed", args...)
}

// tabCloseDeclined is Stay on the prompt of a tab whose close was requested:
// the tab and its page stay as they were.
func (b *browserWiring) declineTabClose(expected *tabCloseRequest, source string) {
	handle := expected.key.Handle()
	b.mu.Lock()
	req := b.tabCloses[handle]
	if req == expected {
		if !req.terminal {
			req.terminal = true
			close(req.declined)
		}
	} else {
		req = nil
	}
	b.mu.Unlock()
	if req == nil {
		return
	}
	if req.purpose == tabCloseAdoptionFailure {
		b.keepAdoptedAfterStay(req.key)
	}
	b.log.Info("browser tab close declined", "module", string(seam.ModuleBrowser), "receipt", true,
		"close_id", req.closeID, "tab_id", req.tabID, "native_handle", handle, "answered_by", source,
		"requested_by", req.source, "waited_ms", time.Since(req.asked).Milliseconds(), "effect", "tab_kept")
}

// tabClosingOrClosed: the tab's page was asked to close, its browser is gone,
// or a quit is asking every page.
func (b *browserWiring) tabClosingOrClosed(host *cef.Host, handle cef.Handle) bool {
	b.mu.Lock()
	closing := b.tabCloses[handle] != nil && !b.tabCloses[handle].terminal
	b.mu.Unlock()
	return closing || host.HandleClosed(handle) || host.WindowClosePending()
}

// awaitToolTabClose gives an agent's close_tab what the page did within a
// bounded wait: closed, asked the person first, declined, or not yet observed.
func (b *browserWiring) awaitToolTabClose(ctx context.Context, tabID string, r *browsertools.TabChangeReceipt) {
	b.mu.Lock()
	var req *tabCloseRequest
	for _, candidate := range b.tabCloses {
		if candidate.tabID == tabID {
			req = candidate
		}
	}
	open := false
	for _, tab := range b.tabs {
		open = open || tab.ID == tabID
	}
	b.mu.Unlock()
	if req == nil {
		if open {
			r.Outcome, r.ErrorCode, r.Error = "pending", "close_not_observed", "The close was requested; the tab is still open."
		}
		return
	}
	if applyToolTabCloseTerminal(req, r) {
		return
	}
	defer applyToolTabCloseTerminal(req, r) // terminal Stay/failure also wins a simultaneous prompt wake
	timer := time.NewTimer(toolTabCloseWait)
	defer timer.Stop()
	select {
	case <-req.closed:
	case <-req.prompted:
		r.Outcome, r.ErrorCode = "pending", "close_waits_on_dialog"
		r.Error = "The page asks before it closes: list_tabs shows its beforeunload dialog. handle_dialog accept leaves (the tab closes); dismiss keeps the tab."
	case <-req.declined:
		r.Outcome, r.ErrorCode, r.Error = "rejected", "close_declined", "The page's Leave this page? dialog was answered Stay; the tab stays open."
	case <-req.failed:
		r.Outcome, r.ErrorCode, r.Error = "rejected", "close_not_started", "The native close was refused before it started; the tab stays open."
	case <-timer.C:
		r.Outcome, r.ErrorCode, r.Error = "pending", "close_not_observed", "The close was requested; the page has not closed yet."
	case <-ctx.Done():
		r.Outcome, r.ErrorCode, r.Error = "pending", "close_not_observed", "The close was requested; the wait for it ended: "+ctx.Err().Error()
	}
}
