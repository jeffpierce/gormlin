//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_page_permission_store.h"
*/
import "C"

import (
	"fmt"
	"strconv"
	"time"
)

// settleChromiumAtStart runs once both request contexts are ready and before
// any page browser exists: permission mapping, then the sweep.
func (h *Host) settleChromiumAtStart() error {
	h.logPagePermissionMapping()
	return h.sweepChromiumPagePermissions()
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
func (h *Host) sweepChromiumPagePermissions() error {
	started := time.Now()
	swept, entries, failures := 0, 0, 0
	for i := 0; ; i++ {
		var out C.shim_pp_sweep_t
		more := false
		if err := h.Do(func() error { more = C.shim_page_permission_sweep(C.int(i), &out) != 0; return nil }); err != nil {
			h.log.Warn("cef.page_permission.chromium_sweep_failed", "module", moduleBrowser, "receipt", true,
				"index", i, "error", err.Error())
			return err
		}
		if !more {
			break
		}
		swept++
		held, left := int(out.held), int(out.left)
		failed := out.cleared == 0 || left != 0 || out.partitioned_cleared == 0 || out.partitioned_left != 0 ||
			(out.default_present != 0 && (out.default_cleared == 0 || out.default_readback_type < 0))
		if held > 0 {
			entries += held
		}
		args := []any{"module", moduleBrowser, "receipt", true, "preference", C.GoString(&out.pref[0]),
			"held", held, "left", left, "cleared", out.cleared != 0, "default_cleared", out.default_cleared != 0,
			"partitioned_held", int(out.partitioned_held), "partitioned_left", int(out.partitioned_left), "partitioned_cleared", out.partitioned_cleared != 0,
			"default_present", out.default_present != 0, "default_readback_type", int(out.default_readback_type), "default_readback_int", int(out.default_readback_int),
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
	if failures != 0 {
		return fmt.Errorf("cef: %d governed Chromium permission resets are unconfirmed; page startup refused", failures)
	}
	return nil
}
