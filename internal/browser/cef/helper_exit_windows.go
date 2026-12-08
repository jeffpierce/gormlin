//go:build windows

package cef

// childExit: on Windows CEF's error_code is the process exit code itself,
// with no wait-status encoding to undo (base/process/kill_win.cc
// GetTerminationStatus: *exit_code = the GetExitCodeProcess value).
func childExit(code int64) (status, signal int64, exited bool) {
	return code, 0, true
}
