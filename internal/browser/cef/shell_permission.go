//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"log/slog"
	"strconv"
)

// goCefPermissionPrompt records every CEF permission prompt decision at its
// decision point in shim_shell_permission.c. The requesting origin is not
// logged; the shell's own origin is the only one this handler can grant.
//
//export goCefPermissionPrompt
func goCefPermissionPrompt(handle C.int, contextKind C.int, permissions C.uint,
	decisionCode C.int, causeCode C.int) {
	decision := map[int]string{0: "default_handling", 1: "accepted", 2: "denied"}[int(decisionCode)]
	cause := map[int]string{
		0: "not_shell_prompt",
		1: "operator_menu_choice",
		2: "not_operator_initiated",
		3: "not_clipboard_only",
		4: "page_request_table_full",
		5: "page_request_context_unavailable",
		6: "page_host_closing",
	}[int(causeCode)]
	kind := "page"
	if int(contextKind) == 2 {
		kind = "shell"
	}
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"context_kind", int(contextKind), "context_kind_name", kind,
		"permissions", "0x" + strconv.FormatUint(uint64(permissions), 16),
		"decision", decision, "cause", cause}
	if h := getActiveHost(); h != nil {
		h.log.Info("cef.permission_prompt", args...)
		return
	}
	slog.Info("cef.permission_prompt", args...)
}
