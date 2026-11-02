//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_page_permission_store.h"
*/
import "C"

import (
	"strconv"
	"time"
)

var colorVariantNames = map[int]string{-1: "context_unavailable", 0: "system", 1: "light", 2: "dark"}

// settleChromiumAtStart runs once both request contexts are ready and before
// any page browser exists: page color scheme, permission mapping, sweep.
func (h *Host) settleChromiumAtStart() {
	h.applyPageColorScheme()
	h.logPagePermissionMapping()
	h.sweepChromiumPagePermissions()
}

// applyPageColorScheme gives web pages the light web default; a page with no
// CSS background showed the dark Chrome theme. The shell keeps its scheme.
func (h *Host) applyPageColorScheme() {
	var page, shell C.int
	err := h.Do(func() error {
		page = C.shim_page_color_scheme(1, 1)
		shell = C.shim_page_color_scheme(2, 0)
		return nil
	})
	args := []any{"module", moduleBrowser, "receipt", true, "want", "light",
		"page_mode", colorVariantNames[int(page)], "shell_mode", colorVariantNames[int(shell)]}
	if err != nil || page != 1 {
		if err != nil {
			args = append(args, "error", err.Error())
		}
		h.log.Warn("cef.page_color_scheme", args...)
		return
	}
	h.log.Info("cef.page_color_scheme", args...)
}

// logPagePermissionMapping records which Chromium content setting each
// Gormlin permission name governs: name=preference(cef_content_setting_types_t).
func (h *Host) logPagePermissionMapping() {
	var prompt, media []string
	_ = h.Do(func() error {
		prompt = kindInfo(promptPermissionNames[:], 0)
		media = kindInfo(mediaPermissionNames[:], 1)
		return nil
	})
	h.log.Info("cef.page_permission.chromium_mapping", "module", moduleBrowser, "receipt", true,
		"prompt", prompt, "media", media)
}

func kindInfo(names []string, media int) []string {
	out := make([]string, 0, len(names))
	for bit, name := range names {
		var typ C.int
		var pref [64]C.char
		if C.shim_page_permission_kind_info(C.int(media), C.int(bit), &typ, &pref[0], 64) == 0 {
			out = append(out, name+"=none")
			continue
		}
		out = append(out, name+"="+C.GoString(&pref[0])+"("+strconv.Itoa(int(typ))+")")
	}
	return out
}

// sweepChromiumPagePermissions clears every decision Chromium holds for the
// governed types; one receipt per preference that held entries or failed.
func (h *Host) sweepChromiumPagePermissions() {
	started := time.Now()
	swept, entries, failures := 0, 0, 0
	for i := 0; ; i++ {
		var out C.shim_pp_sweep_t
		more := false
		if err := h.Do(func() error { more = C.shim_page_permission_sweep(C.int(i), &out) != 0; return nil }); err != nil {
			h.log.Warn("cef.page_permission.chromium_sweep_failed", "module", moduleBrowser, "receipt", true,
				"index", i, "error", err.Error())
			return
		}
		if !more {
			break
		}
		swept++
		held, left := int(out.held), int(out.left)
		failed := out.cleared == 0 || left > 0
		if held > 0 {
			entries += held
		}
		args := []any{"module", moduleBrowser, "receipt", true, "preference", C.GoString(&out.pref[0]),
			"held", held, "left", left, "cleared", out.cleared != 0, "default_cleared", out.default_cleared != 0,
			"held_entries", decodeUTF16(&out.held_text[0], out.held_text_len),
			"held_entries_truncated", out.held_text_truncated != 0, "keys_listed", out.keys_listed != 0}
		switch {
		case failed:
			failures++
			h.log.Warn("cef.page_permission.chromium_sweep", append(args, "error", C.GoString(&out.error[0]))...)
		case held > 0:
			h.log.Info("cef.page_permission.chromium_sweep", args...)
		default:
			h.log.Debug("cef.page_permission.chromium_sweep", args...)
		}
	}
	h.log.Info("cef.page_permission.chromium_swept", "module", moduleBrowser, "receipt", true,
		"preferences", swept, "entries_cleared", entries, "failures", failures,
		"elapsed_ms", time.Since(started).Milliseconds())
}
