//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_page_permission_store.h"
*/
import "C"

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"strconv"
	"unsafe"
)

// ChromiumKeeps is what Chromium's own content setting holds after Gormlin
// answers a request (shim PP_MODE_*). Gormlin's rules stay the one authority.
type ChromiumKeeps int

const (
	// ChromiumKeepsDefault resets Chromium to no decision, so the next request asks Gormlin.
	ChromiumKeepsDefault ChromiumKeeps = 1
	// ChromiumKeepsAllow mirrors an Always-allow rule; pages check it at use (notifications).
	ChromiumKeepsAllow ChromiumKeeps = 2
	// ChromiumKeepsOnce is the legacy document-lifetime ALLOW bookkeeping mode.
	// It does not yet implement the selected current-request-only Once contract:
	// a type-specific native path must prevent reusable future approval.
	ChromiumKeepsOnce ChromiumKeeps = 3
	// ChromiumKeepsBlock supersedes once grants in this exact profile. A native
	// BLOCK shadow prevents inherited ALLOW defeating the current host choice;
	// that shadow is always recomputed from the saved/session rule owner.
	ChromiumKeepsBlock ChromiumKeeps = 4
)

var chromiumKeepNames = map[int]string{0: "left", 1: "default", 2: "allow", 3: "once", 4: "block_rule_shadow"}

var chromiumCauseNames = map[int]string{1: "answered", 2: "withdrawn", 3: "browser_closed",
	4: "navigated", 5: "request_table_full", 6: "once_table_full", 7: "profile_retiring", 8: "shutdown",
	9: "request_context_unavailable", 10: "host_closing", 11: "current_owner_reconciled"}

// contentSettingName names a cef_content_setting_values_t readback from the shim.
func contentSettingName(v int) string {
	switch v {
	case -1:
		return "no_chromium_setting"
	case -2:
		return "content_context_unavailable"
	case 0:
		return "default"
	case 1:
		return "allow"
	case 2:
		return "block"
	case 3:
		return "ask"
	case 4:
		return "session_only"
	}
	return "value_" + strconv.Itoa(v)
}

func embargoOutcome(v int) string {
	switch v {
	case 1:
		return "cleared"
	case 0:
		return "none"
	}
	return "not_cleared"
}

// chromiumSettings pairs each requested permission with Chromium's readback.
func chromiumSettings(mask uint32, media bool, values []C.int) ([]string, bool) {
	names := PagePermissionNames(mask, media)
	out := make([]string, 0, len(names))
	failed := false
	for bit, i := 0, 0; bit < 32 && i < len(names); bit++ {
		if mask&(1<<bit) == 0 {
			continue
		}
		v := int(values[bit])
		failed = failed || v == -2
		out = append(out, names[i]+"="+contentSettingName(v))
		i++
	}
	return out, failed
}

// goCefPagePermissionChromium is the receipt for every change the shim makes
// to Chromium's own copy (shim_pp_settle).
//
//export goCefPagePermissionChromium
func goCefPagePermissionChromium(handle C.int, requestID C.ulonglong, cause C.int, mode C.int,
	media C.int, requested C.uint, origin *C.ushort, originLen C.int, values *C.int, embargo C.int, confirmed C.int,
	epoch C.ulonglong, browser C.ulonglong, profile C.ulonglong, kind C.int) {
	settings, failed := chromiumSettings(uint32(requested), media != 0, unsafe.Slice(values, 32))
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"request_id", uint64(requestID), "cause", chromiumCauseNames[int(cause)],
		"host_epoch", uint64(epoch), "native_browser_key", uint64(browser), "profile_generation", uint64(profile), "profile_kind", int(kind),
		"chromium_keeps", chromiumKeepNames[int(mode)], "origin", decodeUTF16(origin, originLen),
		"chromium_settings", settings, "chromium_embargo_data", embargoOutcome(int(embargo)), "shadow_confirmed_at_write", confirmed != 0}
	level := slog.LevelInfo
	if failed || embargo < 0 || confirmed == 0 {
		level = slog.LevelWarn
	}
	if owner, live := nativeHosts.Load(uint64(epoch)); live {
		h := owner.(*Host)
		if reader := h.pagePermissionPolicy.Load(); reader != nil && reader.read != nil {
			policy := reader.read(PagePermissionPolicyQuery{Profile: permissionProfile(uint64(epoch), uint64(browser), uint64(profile), int(kind), Handle(handle)),
				ContextOnly: browser == 0, Origin: decodeUTF16(origin, originLen), Names: PagePermissionNames(uint32(requested), media != 0)})
			pending := false
			for _, rule := range policy.Rules {
				pending = pending || rule.Pending
			}
			args = append(args, "owner_config_revision_observed_after_effect", policy.ConfigRevision, "owner_session_revision_observed_after_effect", policy.SessionRevision,
				"owner_intent_pending_observed_after_effect", pending, "effect_policy", "current_owner_shadow")
		}
		h.log.Log(context.Background(), level, "cef.page_permission.chromium", args...)
		return
	}
	slog.Log(context.Background(), level, "cef.page_permission.chromium", args...)
}

// pagePermissionBit finds the CEF bit a stored rule name was recorded from.
func pagePermissionBit(name string) (media bool, bit int, ok bool) {
	for i, n := range promptPermissionNames {
		if n == name {
			return false, i, true
		}
	}
	for i, n := range mediaPermissionNames {
		if n == name {
			return true, i, true
		}
	}
	return false, 0, false
}

func cBool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// PagePermissionMirrorObservation separates the current owner revision/rule
// from the native readback. A queued captured decision is never replayed.
type PagePermissionMirrorObservation struct {
	Setting, Rule string
	Revision      uint64
}

func (h *Host) MirrorPagePermission(origin, name string) (PagePermissionMirrorObservation, error) {
	observation := PagePermissionMirrorObservation{Setting: contentSettingName(-1)}
	media, bit, ok := pagePermissionBit(name)
	if !ok {
		return observation, nil
	}
	units := utf16Units(origin)
	var got C.int
	var revision C.ulonglong
	var decision C.int
	err := h.Do(func() error {
		got = C.shim_page_permission_mirror_current(C.ulonglong(h.life.epoch), u16ptr(units), C.int(len(units)), cBool(media), C.int(bit), &revision, &decision)
		runtime.KeepAlive(units)
		return nil
	})
	if err != nil {
		return observation, err
	}
	observation.Setting, observation.Revision = contentSettingName(int(got)), uint64(revision)
	observation.Rule = map[int]string{1: "allow", 2: "block", 3: "pending"}[int(decision)]
	if got == -2 {
		return observation, errors.New("cef: the content request context is unavailable")
	}
	if got == -3 {
		return observation, ErrPagePermissionRuleChanged
	}
	if got == -4 {
		return observation, ErrPagePermissionShadowUnavailable
	}
	return observation, nil
}
