//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"fmt"
	"log/slog"
)

//export goCefContextMenu
func goCefContextMenu(handle C.int, policy C.int, selection C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.context_menu.no_active_host", "module", moduleBrowser,
			"handle", int(handle))
		return
	}
	name := "unknown"
	switch int(policy) {
	case 1:
		name = "shell_suppressed"
	case 2:
		name = "editable_commands"
	case 3:
		name = "browser_actions"
	}
	h.log.Info("cef.context_menu.policy", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "policy", name, "has_selection", selection != 0)
}

//export goCefContextMenuCommand
func goCefContextMenuCommand(handle C.int, command C.int, performed C.int) {
	h := getActiveHost()
	if h == nil {
		return
	}
	name := "unknown"
	switch int(command) {
	case 26501:
		name = "back"
	case 26502:
		name = "forward"
	case 26503:
		name = "reload"
	case 26504:
		name = "gormlin_home"
	case 26505:
		name = "open_link_tab"
	}
	h.log.Info("cef.context_menu.command", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "command", name, "performed", performed != 0)
}

//export goCefContextMenuPresentation
func goCefContextMenuPresentation(handle C.int, styled C.int, selected C.int, dpi C.int,
	highContrast C.int, drawCalls C.int, fontStatus C.int, fontError C.int,
	fallback C.int, drawnBackground C.uint, requestedBackground C.uint) {
	h := getActiveHost()
	if h == nil {
		return
	}
	h.log.Info("cef.context_menu.presentation", "module", moduleBrowser, "receipt", true,
		"handle", int(handle), "styled", styled != 0, "inter_loaded", fontStatus == 1,
		"font_status", int(fontStatus), "font_error", int(fontError),
		"forced_colors", highContrast != 0, "owner_draw_calls", int(drawCalls),
		"drawn_background", menuColor(drawnBackground),
		"requested_background", menuColor(requestedBackground),
		"fallback_reason", int(fallback), "dpi", int(dpi),
		"selected_command_id", int(selected))
}

func menuColor(value C.uint) string {
	if value == 0xffffffff {
		return "unavailable"
	}
	v := uint32(value)
	return fmt.Sprintf("#%02x%02x%02x", v&0xff, (v>>8)&0xff, (v>>16)&0xff)
}
