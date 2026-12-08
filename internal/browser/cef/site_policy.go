//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_context_kind.h"
#include "shim_site_policy.h"
*/
import "C"

// SitePolicyTarget is the live CEF browser and, for a popup, the exact tab
// that owned it at creation. IO callbacks use this lifecycle projection
// instead of reading the shim's UI-only slot table.
type SitePolicyTarget struct {
	Key, Opener BrowserKey
	Headless    bool
}

type SitePolicy func(SitePolicyTarget, string, string) bool

func (h *Host) SetSitePolicy(policy SitePolicy) {
	h.life.sitePolicy.Store(&policy)
}

func (h *Host) trackSiteTarget(key BrowserKey, browserID, openerID, kind, state int) {
	if browserID < 0 {
		return
	}
	if state == 2 {
		delete(h.life.siteTargets, browserID)
		return
	}
	if state != 1 || kind != C.SHIM_CONTEXT_CONTENT && kind != C.SHIM_CONTEXT_PRIVATE && kind != C.SHIM_CONTEXT_AGENT {
		return
	}
	target, exists := h.life.siteTargets[browserID]
	if !exists {
		opener := h.life.siteTargets[openerID]
		target.Opener = opener.Key
		if target.Opener.Handle() == 0 {
			target.Opener = opener.Opener
		}
	}
	target.Key, target.Headless = key, kind == C.SHIM_CONTEXT_AGENT
	h.life.siteTargets[browserID] = target
}

//export goCefSiteBlocked
func goCefSiteBlocked(browserID, kind C.int, raw *C.ushort, length C.int) C.int {
	h := getActiveHost()
	if h == nil {
		return 0
	}
	policy := h.life.sitePolicy.Load()
	if policy == nil || *policy == nil {
		return 0
	}
	h.life.mu.Lock()
	target, ok := h.life.siteTargets[int(browserID)]
	h.life.mu.Unlock()
	if !ok {
		return 0
	}
	hop := "navigation"
	switch kind {
	case C.SHIM_SITE_FRAME:
		hop = "frame"
	case C.SHIM_SITE_REDIRECT:
		hop = "redirect"
	case C.SHIM_SITE_RESOURCE:
		hop = "resource"
	case C.SHIM_SITE_POPUP:
		hop = "popup"
	}
	if (*policy)(target, hop, decodeUTF16(raw, length)) {
		return 1
	}
	return 0
}
