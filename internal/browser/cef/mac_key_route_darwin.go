//go:build darwin

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"log/slog"
	"strings"
	"sync/atomic"
)

// Native stages a macOS Command shortcut can pass through before Gormlin acts
// on it, in the order AppKit and CEF offer it. The numbers are the C contract
// in shim_mac_key_route.h.
var macKeyRouteStages = [...]string{1: "local_monitor", 2: "send_event", 3: "cef_pre_key", 4: "pump_dequeue"}

var macKeyMonitorReasons = [...]string{1: "app_init", 2: "after_cef_window", 3: "shell_key_install", 4: "page_window_created"}

// goCefMacKeyMonitorInstalled is the receipt that Gormlin's AppKit key
// monitor exists, so "no route line" can't mean "no monitor".
//
//export goCefMacKeyMonitorInstalled
func goCefMacKeyMonitorInstalled(reason, generation, replaced C.int) {
	log := slog.Default()
	if h := getActiveHost(); h != nil && h.log != nil {
		log = h.log
	}
	name := rawCode("monitor_reason", int(reason))
	if r := int(reason); r > 0 && r < len(macKeyMonitorReasons) {
		name = macKeyMonitorReasons[r]
	}
	log.Info("cef.mac.key_route.monitor_installed", "module", moduleBrowser, "receipt", true,
		"reason", name, "generation", int(generation), "replaced", replaced != 0)
}

// Modifier bits as encoded by shim_mac_key_modifiers / the CEF route.
const (
	macKeyCommand = 1 << iota
	macKeyShift
	macKeyOption
	macKeyControl
)

var macKeyRouteSeq atomic.Uint64

// macKeyTargets names the window that held key status when a key-down was
// seen (shim_mac_key_route_darwin.m key_target).
var macKeyTargets = [4]string{"none", "shell", "page", "other"}

// goCefMacKeyRoute records where a key-down was seen and whether that stage
// acted on it. A Command shortcut reports its letter or digit; a plain key
// reports key "none" (never which key), as the positive control that the
// stage receives keyboard input at all. A quit route is an Info receipt so a
// delivered Command-Q is visible without debug; everything else is Debug
// under "browser".
//
//export goCefMacKeyRoute
func goCefMacKeyRoute(stage, key, modifiers, handled, quit, target C.int, responder *C.char) {
	log := slog.Default()
	if h := getActiveHost(); h != nil && h.log != nil {
		log = h.log
	}
	if quit == 0 && !moduleDebugEnabled(log, moduleBrowser) {
		return
	}
	name := rawCode("stage", int(stage))
	if s := int(stage); s > 0 && s < len(macKeyRouteStages) && macKeyRouteStages[s] != "" {
		name = macKeyRouteStages[s]
	}
	attrs := []any{"module", moduleBrowser, "stage", name, "key", macKeyName(int(key)),
		"modifiers", macKeyModifiers(int(modifiers)), "handled", handled != 0,
		"key_window", macKeyTargets[int(target)&3], "first_responder", C.GoString(responder),
		"seq", macKeyRouteSeq.Add(1)}
	if quit != 0 {
		log.Info("cef.mac.key_route.quit", append(attrs, "receipt", true)...)
		return
	}
	log.Debug("cef.mac.key_route", attrs...)
}

func macKeyName(key int) string {
	switch {
	case key >= 'a' && key <= 'z', key >= '0' && key <= '9':
		return string(rune(key))
	case key == 0:
		return "none"
	default:
		return "other"
	}
}

func macKeyModifiers(bits int) string {
	var parts []string
	for _, m := range []struct {
		bit  int
		name string
	}{{macKeyCommand, "command"}, {macKeyShift, "shift"}, {macKeyOption, "option"}, {macKeyControl, "control"}} {
		if bits&m.bit != 0 {
			parts = append(parts, m.name)
		}
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}
