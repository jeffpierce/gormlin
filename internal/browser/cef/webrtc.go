//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_webrtc.h"
*/
import "C"

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// How long a page has to say whether it can use WebRTC. A new browser's
// renderer process may still be starting, which took over 3 seconds on a busy
// machine; a page that is open and does not answer is stuck.
const (
	WebRTCPageWait       = 3 * time.Second
	WebRTCNewBrowserWait = 10 * time.Second
	webRTCPoll           = 100 * time.Millisecond
)

var errWebRTCUnruled = errors.New("cef: this browser cannot be kept from WebRTC")

// WebRTCEvent is news from a page the host did not ask about: it tried to open
// a WebRTC connection and was refused, or (Unruled) it arrived with WebRTC
// although its browser must not have it.
type WebRTCEvent struct {
	BrowserID int
	Unruled   bool
}

var (
	webRTCChecks sync.Map // uint64 nonce -> chan bool, one answer per frame
	webRTCNonce  atomic.Uint64
	webRTCArmed  atomic.Int64 // when renderers were told to report, Unix milliseconds; 0 not
	webRTCTold   atomic.Bool  // ArmWebRTC was called once, before any page
	webRTCNews   atomic.Pointer[func(WebRTCEvent)]
)

// SetWebRTCNews sets who hears of it. The call comes on CEF's UI thread and
// must not wait.
func (h *Host) SetWebRTCNews(news func(WebRTCEvent)) { webRTCNews.Store(&news) }

//export goCefWebRTC
func goCefWebRTC(browserID C.int, nonce C.ulonglong, ruled, attempt C.int) {
	if nonce != 0 {
		if answers, ok := webRTCChecks.Load(uint64(nonce)); ok {
			select {
			case answers.(chan bool) <- ruled != 0:
			default:
			}
		}
		return
	}
	if news := webRTCNews.Load(); news != nil && (attempt != 0 || ruled == 0) {
		(*news)(WebRTCEvent{BrowserID: int(browserID), Unruled: attempt == 0})
	}
}

// ArmWebRTC says whether any agent has site rules. Until one has, renderers do
// not keep account of the pages Chromium may bring back from memory. The first
// call comes before the first page.
func (h *Host) ArmWebRTC(armed bool) {
	first := !webRTCTold.Swap(true)
	if armed == (webRTCArmed.Load() != 0) {
		return
	}
	on, at := C.int(0), int64(0)
	if armed {
		on, at = 1, time.Now().UnixMilli()
		if first {
			at = 1 // every page reports from its start
		}
	}
	webRTCArmed.Store(at)
	C.shim_rtc_arm(on) // one atomic store
}

// checkWebRTC asks every frame whether its document was made without WebRTC.
// neutralise also takes it from the ones that were not, as far as that goes.
func (h *Host) checkWebRTC(ctx context.Context, browserID int, neutralise bool, wait time.Duration) (bool, error) {
	nonce, answers := webRTCNonce.Add(1), make(chan bool, 4096)
	webRTCChecks.Store(nonce, answers)
	defer webRTCChecks.Delete(nonce)
	asked, late := 0, C.int(0)
	if neutralise {
		late = 1
	}
	if err := h.DoContentContext(ctx, func() error {
		asked = int(C.shim_rtc_check(C.int(browserID), late, C.ulonglong(nonce)))
		return nil
	}); err != nil {
		return false, err
	}
	if asked == 0 {
		return false, errWebRTCUnruled
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	clean := true
	for ; asked > 0; asked-- {
		select {
		case ruled := <-answers:
			clean = clean && ruled
		case <-timer.C:
			return false, errors.New("cef: a frame of the page did not say whether it can use WebRTC")
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	return clean, nil
}

// WebRTCFree reports whether every document the browser shows was made without
// WebRTC. It changes nothing.
func (h *Host) WebRTCFree(ctx context.Context, browserID int) (bool, error) {
	return h.checkWebRTC(ctx, browserID, false, WebRTCPageWait)
}

// DenyWebRTC keeps every document the browser makes from now on from WebRTC.
func (h *Host) DenyWebRTC(ctx context.Context, browserID int) error {
	return h.DoContentContext(ctx, func() error {
		if C.shim_rtc_set(C.int(browserID), C.SHIM_RTC_DENY) == 0 {
			return errWebRTCUnruled
		}
		return nil
	})
}

// SettleWebRTC follows DenyWebRTC. It waits until no document made earlier can
// come back from Chromium's memory. free is false while the page showing was
// made earlier: it may hold a connection. wait is how long the page has to answer.
func (h *Host) SettleWebRTC(ctx context.Context, browserID int, wait time.Duration) (free bool, err error) {
	if free, err = h.checkWebRTC(ctx, browserID, true, wait); err != nil {
		return false, err
	}
	// Renderers look twice a second once armed, and may take a while to notice.
	reported := time.UnixMilli(webRTCArmed.Load()).Add((C.SHIM_RTC_IDLE_MS + 1000) * time.Millisecond)
	for deadline := time.Now().Add(12 * time.Second); ; {
		left := 0
		if err := h.DoContentContext(ctx, func() error {
			left = int(C.shim_rtc_unsettled(C.int(browserID)))
			return nil
		}); err != nil || left == 0 && time.Now().After(reported) {
			return free, err
		}
		if left != 0 && time.Now().After(deadline) {
			return false, errors.New("cef: an earlier page of this tab may still be in memory with WebRTC")
		}
		select {
		case <-time.After(webRTCPoll):
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// WebRTCRuled reports whether DenyWebRTC holds, or did when the page showing
// loaded. It asks no renderer, so it answers while the page waits in a dialog.
func (h *Host) WebRTCRuled(ctx context.Context, browserID int) (ruled bool, err error) {
	err = h.DoContentContext(ctx, func() error {
		rule := C.shim_rtc_rule(C.int(browserID))
		ruled = rule == C.SHIM_RTC_DENY || rule == C.SHIM_RTC_PAGE
		return nil
	})
	return ruled, err
}

// ReleaseWebRTC ends DenyWebRTC. The page showing keeps its rule, frames it
// adds included; the next page the browser loads has WebRTC again. The order
// among UI-thread work is the caller's: a navigation issued later follows it.
func (h *Host) ReleaseWebRTC(browserID int) {
	ticket := h.Dispatch(context.Background(), DispatchContent, nil, func() error {
		if C.shim_rtc_set(C.int(browserID), C.SHIM_RTC_PAGE) == 0 {
			return errWebRTCUnruled
		}
		return nil
	})
	go func() {
		if _, err := ticket.Wait(context.Background()); err != nil {
			h.log.Warn("cef.webrtc.release_failed", "module", moduleBrowser, "receipt", true, "browser_id", browserID,
				"cause", err.Error(), "effect", "this_browser_keeps_webrtc_blocked")
		}
	}()
}
