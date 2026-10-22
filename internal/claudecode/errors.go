package claudecode

import "github.com/jeffpierce/gormlin/internal/seam"

// Error is one typed refusal of a Claude Code setup command. Cause is copied from
// seam's closed refusal vocabulary (wire-contract.v1.md, "Refusal cause
// vocabulary"), so the bridge renders it as one glyph+word without parsing text.
//
// Detail is a fixed host-owned token, not a message from a program: no command
// output, stderr body, provider text, or credential material may reach it. Op
// names the step that refused.
type Error struct {
	Op     string
	Cause  seam.RefusalCause
	Detail string
	Err    error
}

// The closed Detail vocabulary. Every refusal this package produces names one of
// these, so a log or a receipt answers "why" without a source read.
const (
	DetailNpmAbsent          = "npm-absent"
	DetailClaudeAbsent       = "claude-absent"
	DetailConsentMissing     = "consent-missing"
	DetailConsentMismatch    = "consent-mismatch"
	DetailCommandIDMissing   = "command-id-missing"
	DetailInstallExitNonzero = "install-exit-nonzero"
	DetailInstallTimedOut    = "install-timed-out"
	DetailInstallCancelled   = "install-cancelled"
	DetailExecUnavailable    = "exec-unavailable"
	DetailLauncherAbsent     = "terminal-launcher-unavailable"
	DetailPathNotLaunchable  = "path-not-launchable"
	DetailHelpUnreadable     = "cli-help-unreadable"
	DetailTerminalOpenFailed = "terminal-open-failed"
)

func (e *Error) Error() string {
	if e == nil {
		return "claudecode: refused"
	}
	out := "claudecode: " + e.Op + " refused: " + e.Detail
	if e.Err != nil {
		out += ": " + e.Err.Error()
	}
	return out
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// RefusalCause is the method the bridge reads (route_native_filepick.go's
// filePickCause established the shape), so the bridge needs no import of this
// package's error type to classify a refusal.
func (e *Error) RefusalCause() seam.RefusalCause {
	if e == nil {
		return seam.RefusalUnclassified
	}
	return e.Cause.Wire()
}

// refuse builds one typed refusal.
func refuse(op string, cause seam.RefusalCause, detail string, err error) *Error {
	return &Error{Op: op, Cause: cause, Detail: detail, Err: err}
}
