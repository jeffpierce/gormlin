package cef

import "errors"

// ErrSandboxHandoffRefused is a missing or incompatible native bootstrap
// handoff, not a generic DLL load failure. A child returns EX_NOPERM.
var ErrSandboxHandoffRefused = errors.New("CEF sandbox handoff refused")

// Exit statuses a CEF helper uses to say why it refused to run, so the host's
// cef.renderer.terminated receipt names the cause instead of a bare number.
// Chromium's own result codes stop at 42 (content/public/common/result_codes.h
// and chrome/common/chrome_result_codes.h, CHROME_RESULT_CODE_CHROME_LAST_CODE
// == 43), so these two values are not ambiguous with an engine exit.
const (
	// HelperExitBootstrapFailed: the process gate classified this process as a
	// CEF helper and the helper could not finish bootstrapping (release dir,
	// framework preflight, framework load or API hash). It exits rather than
	// falling through into application startup (cmd/gormlin/cefchild.go).
	HelperExitBootstrapFailed = 70 // sysexits EX_SOFTWARE
	// HelperExitSandboxRefused: the helper is not inside its sandbox and
	// Chromium's policy does not exempt its type (shim.h
	// SHIM_HELPER_EXIT_SANDBOX_REFUSED; macOS shim_core_darwin.c).
	HelperExitSandboxRefused = 77 // sysexits EX_NOPERM
)

// HelperExitCause names a helper refusal from the error_code CEF reports for a
// dead child, or "" for anything else. The code is decoded per platform first
// (childExit): on macOS and Linux it is a raw wait status, not an exit code.
// The detail is in the helper's own CEF_SANDBOX line in cef.log.
func HelperExitCause(code int64) string {
	status, _, exited := childExit(code)
	if !exited {
		return ""
	}
	switch status {
	case HelperExitBootstrapFailed:
		return "helper_bootstrap_failed"
	case HelperExitSandboxRefused:
		return "helper_sandbox_refused"
	}
	return ""
}

// HelperExitAttrs are the decoded receipt fields for a dead child's
// error_code; the caller keeps the raw error_code beside them. exit_status is
// -1 and exit_signal names the signal when the child did not exit normally.
func HelperExitAttrs(code int64) []any {
	status, signal, exited := childExit(code)
	if !exited {
		status = -1
	}
	return []any{"exit_status", status, "exit_signal", signal, "exit_cause", HelperExitCause(code)}
}
