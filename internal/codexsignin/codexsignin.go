// Package codexsignin opens a visible terminal running `codex login` against
// one Gormlin Codex account's own sign-in home (CODEX_HOME). Per the project lead's decision
// the operator signs in through Codex itself; this package only starts that program where the account reads its
// login. It never reads the window, the browser flow or the file Codex writes:
// the account's route picks the new login up from that file at its next
// activation, and the provider log names the outcome.
package codexsignin

import (
	"errors"
	"github.com/jeffpierce/gormlin/internal/provider/codex/launchspec"
	"os"
	"path/filepath"
	"strings"
)

// WindowTitle names the terminal so the operator can tell which window is
// Gormlin's sign-in.
const WindowTitle = "Gormlin: Codex sign-in"

// Closed launch failure causes.
const (
	CausePathNotLaunchable = "path_not_launchable"
	CauseLauncherAbsent    = "launcher_absent"
	CauseTerminalFailed    = "terminal_open_failed"
)

// Error is a launch refusal with a closed cause. Its text never carries an
// operating-system message or any environment value.
type Error struct {
	Cause string
	err   error
}

func (e *Error) Error() string { return "codex sign-in could not open a terminal (" + e.Cause + ")" }
func (e *Error) Unwrap() error { return e.err }

func refuse(cause string, err error) error { return &Error{Cause: cause, err: err} }

// Cause returns the closed cause of a launch error, or "" for nil.
func Cause(err error) string {
	var typed *Error
	if errors.As(err, &typed) && typed != nil {
		return typed.Cause
	}
	if err == nil {
		return ""
	}
	return CauseTerminalFailed
}

// Plan is what will run: the executable, its arguments, and the one
// environment value it is given. It holds no credential.
type Plan struct {
	Executable string
	Arguments  []string
	CodexHome  string
}

// NewPlan builds the login invocation for one sign-in home. Both paths must be
// absolute and representable on a command line.
func NewPlan(executable, codexHome string) (Plan, error) {
	if !filepath.IsAbs(executable) || !filepath.IsAbs(codexHome) || !launchable(executable) || !launchable(codexHome) {
		return Plan{}, refuse(CausePathNotLaunchable, nil)
	}
	binary, prefix, err := launchspec.Resolve(executable, os.Environ())
	if err != nil {
		return Plan{}, refuse(CauseLauncherAbsent, err)
	}
	if !launchable(binary) {
		return Plan{}, refuse(CausePathNotLaunchable, nil)
	}
	return Plan{Executable: filepath.Clean(binary), Arguments: launchspec.Args(prefix, "login"), CodexHome: filepath.Clean(codexHome)}, nil
}

// CommandLine is the exact invocation shown to the operator and logged.
func (p Plan) CommandLine() string {
	parts := []string{"CODEX_HOME=" + quote(p.CodexHome), quote(p.Executable)}
	for _, arg := range p.Arguments {
		parts = append(parts, quote(arg))
	}
	return strings.Join(parts, " ")
}

func launchable(value string) bool {
	return strings.TrimSpace(value) == value && value != "" && !strings.ContainsAny(value, "&|<>^\"'`%\r\n\x00")
}

func quote(value string) string {
	if strings.ContainsAny(value, " \t") {
		return `"` + value + `"`
	}
	return value
}

// shellScript is the POSIX script a macOS Terminal window runs: it exports
// CODEX_HOME for this one process tree, runs login, and reports its exit.
func shellScript(plan Plan) string {
	values := append([]string{plan.Executable}, plan.Arguments...)
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, singleQuote(value))
	}
	return "#!/bin/sh\n" +
		"printf '\\033]0;" + WindowTitle + "\\007'\n" +
		"CODEX_HOME=" + singleQuote(plan.CodexHome) + "\n" +
		"export CODEX_HOME\n" +
		strings.Join(quoted, " ") + "\n" +
		"status=$?\n" +
		"printf 'Codex sign-in finished (exit %s). Gormlin picks the new sign-in up within a few seconds. You can close this window.\\n' \"$status\"\n"
}

func singleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
