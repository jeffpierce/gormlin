//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import "log/slog"

const EventShellContextMenuCommand EventKind = 21
const EventShellContextMenuNotice EventKind = 22

//export goCefShellContextMenuCommand
func goCefShellContextMenuCommand(handle C.int, token C.int, index C.int,
	label *C.ushort, labelLen C.int) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("shell.context_menu.command", "module", moduleBrowser,
			"receipt", true, "operation_id", nextContextMenuOperationID("command"),
			"handle", int(handle), "token", int(token),
			"index", int(index), "item_label", decodeUTF16(label, labelLen),
			"performed", false, "cause", "host_unavailable")
		return
	}
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventShellContextMenuCommand,
		ContextKind: 2, ContextTarget: decodeUTF16(label, labelLen),
		ContextFrameID: int64(token), ContextMenuIndex: int(index)})
}
