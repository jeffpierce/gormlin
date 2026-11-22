//go:build windows

package cef

import "C"

import "log/slog"

//export goCefPageStackRepair
func goCefPageStackRepair(handle C.int, page, renderer C.ulonglong, restored C.int, nativeError C.uint) {
	host := getActiveHost()
	if host == nil {
		return
	}
	level := slog.LevelInfo
	if restored == 0 {
		level = slog.LevelWarn
	}
	host.log.Log(nil, level, "cef.page.input_stack", "module", moduleBrowser,
		"receipt", true, "handle", int(handle), "page_hwnd", uint64(page),
		"shell_renderer_hwnd", uint64(renderer), "restored", restored != 0,
		"win32_error", uint32(nativeError), "cause", "shell_renderer_above_presented_page")
}
