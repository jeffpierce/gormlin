//go:build windows

package cef

/*
#include "shim.h"
*/
import "C"

// TaskbarReady closes only after Explorer sends TaskbarButtonCreated to the
// CEF-owned top-level window. It is not inferred from HWND creation or a timer.
func (h *Host) TaskbarReady() <-chan struct{} { return h.taskbarReady }

//export goCefTaskbarReady
func goCefTaskbarReady() {
	h := getActiveHost()
	if h == nil {
		return
	}
	h.taskbarReadyOnce.Do(func() { close(h.taskbarReady) })
	h.log.Info("cef.views.taskbar.ready", "module", moduleBrowser,
		"receipt", true, "source", "TaskbarButtonCreated")
}
