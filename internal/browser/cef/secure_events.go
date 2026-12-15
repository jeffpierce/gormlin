//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/origin"
)

// EventSecureRefusal is a secure tab's refused navigation or download, decided
// natively (shim_secure_nav.c, shim_download.c). Its receipt is already
// written; the consumer shows the operator why.
const EventSecureRefusal EventKind = 60 // Go-only: never a SHIM_EV code; popups own 40-49

// SecureRefusal carries what a secure-tab refusal may name: the stable code,
// the origin only, and where it was refused.
type SecureRefusal struct {
	Code   string // secure_tab_download_refused, or the reach gate's cause
	Origin string // scheme://host[:port], lower case; never a path
	Stage  string // can_download, before_download, download_updated, before_browse
	Popup  bool   // refused in a popup frame the secure tab opened, not the tab itself
}

// SecureNavigationGate decides whether a secure tab may load a main-frame
// origin. It runs on the CEF UI thread inside on_before_browse, so it must
// answer from memory and never block or call back into the Host.
type SecureNavigationGate func(origin string) (allowed bool, cause string)

var secureGate atomic.Pointer[SecureNavigationGate]

// SetSecureNavigationGate installs the reach gate. Until a gate is installed,
// or after nil, every secure navigation to a non-local origin is refused with
// secure_reach_unwired: a missing gate is a wiring defect, never unrestricted
// reach. Local documents (about:, gormlin://home) are never gated.
func (h *Host) SetSecureNavigationGate(gate SecureNavigationGate) {
	if gate == nil {
		secureGate.Store(nil)
	} else {
		secureGate.Store(&gate)
	}
	h.log.Info("browser.secure.reach_gate_set", "module", moduleBrowser, "receipt", true,
		"gate_installed", gate != nil)
}

func secureLocalOrigin(o string) bool {
	return o == "about:" || o == "gormlin://home"
}

//export goCefSecureNavigationAllowed
func goCefSecureNavigationAllowed(handle C.int, popup C.int, raw *C.ushort, rawLen C.int, truncated C.int) C.int {
	h := getActiveHost()
	if h == nil {
		return 0 // no host to decide or receipt it: refuse (fail closed)
	}
	gate := secureGate.Load()
	url := decodeUTF16(raw, rawLen)
	o := origin.Of(url)
	if truncated != 0 {
		o = origin.OfTruncated(url)
	}
	if secureLocalOrigin(o) {
		return 1
	}
	started := time.Now()
	allowed, cause := true, ""
	switch {
	case gate == nil:
		allowed, cause = false, "secure_reach_unwired"
		h.log.Error("browser.secure.reach_unwired", "module", moduleBrowser, "receipt", true,
			"handle", int(handle), "origin", o, "effect", "navigation_refused")
	case o == origin.Unreadable:
		allowed, cause = false, "origin_unreadable"
	default:
		allowed, cause = (*gate)(o)
	}
	elapsed := time.Since(started).Microseconds()
	if allowed {
		h.log.Debug("browser.secure.navigation_allowed", "module", moduleBrowser, "handle", int(handle),
			"origin", o, "popup", popup != 0, "decision_us", elapsed)
		return 1
	}
	cause = secureCauseCode(cause)
	h.log.Info("browser.secure.navigation_refused", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "origin", o, "cause", cause, "popup", popup != 0, "decision_us", elapsed)
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventSecureRefusal, SecureRefusal: SecureRefusal{
		Code: cause, Origin: o, Stage: "before_browse", Popup: popup != 0}})
	return 0
}

// secureCauseCode keeps a gate's cause only when it is a stable snake_case
// code; the cause reaches receipts, the block page URL and the shell.
func secureCauseCode(cause string) string {
	if cause == "" || len(cause) > 64 {
		return "origin_not_in_reach"
	}
	for _, r := range cause {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
			return "origin_not_in_reach"
		}
	}
	return cause
}

var secureDownloadStages = map[C.int]string{
	1: "can_download", 2: "before_download", 3: "download_updated", 6: "save_page",
	4: "context_menu", 5: "owned_attachment",
}

//export goCefSecureDownloadRefused
func goCefSecureDownloadRefused(handle C.int, stage C.int, raw *C.ushort, rawLen C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	o := origin.Of(decodeUTF16(raw, rawLen))
	where := secureDownloadStages[stage]
	h.log.Info("browser.secure.download_refused", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "origin", o, "stage", where, "code", "secure_tab_download_refused")
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventSecureRefusal, SecureRefusal: SecureRefusal{
		Code: "secure_tab_download_refused", Origin: o, Stage: where}})
}
