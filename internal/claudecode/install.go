package claudecode

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// InstallOutcome is what one install run actually did. ExitCode is npm's own exit
// code, present whether the run succeeded or failed, because "it failed" and "it
// failed with 1" are different amounts of help. ClaudePath and ClaudeFound are the
// re-observed prerequisite row after the run: the install is only really done when
// this host can see the program it installed.
//
// No field carries command output. The install's stdout and stderr are a package
// manager's arbitrary text, so they reach neither this struct, the reply, nor the
// receipt (arbitrary bodies never go in debug output by default).
type InstallOutcome struct {
	State       State
	ExitCode    int
	NpmPath     string
	ClaudePath  string
	ClaudeFound bool
	DurationMS  int64
	ObservedAt  string
}

// Install runs the one consented command line. The caller (the bridge route) has
// already verified the operator's consent names exactly InstallCommandLine; this
// method verifies the machine can run it and then runs it once.
//
// progress is called with StateRunning at the moment the process is about to be
// started, so the page's state row moves off "starting" from an observed fact
// rather than from a timer. A nil progress is allowed.
//
// It returns the outcome in both the success and the failure case, so a failed
// install still reports its exit code, alongside the typed refusal.
func (s *Setup) Install(ctx context.Context, commandID string, progress func(State)) (InstallOutcome, error) {
	outcome := InstallOutcome{State: StateFailed}
	if s == nil {
		return outcome, refuse("install", seam.RefusalCapabilityNotWired, DetailExecUnavailable, nil)
	}
	outcome.ObservedAt = s.now().UTC().Format(time.RFC3339Nano)
	if commandID == "" {
		return outcome, refuse("install", seam.RefusalMissingCoordinates, DetailCommandIDMissing, nil)
	}
	if s.exec == nil {
		return outcome, refuse("install", seam.RefusalCapabilityNotWired, DetailExecUnavailable, nil)
	}
	npmPath, found := s.locate(seam.CredentialSourceKindNpmExecutable)
	if !found || !shellSafePath(npmPath) {
		detail := DetailNpmAbsent
		if found {
			detail = DetailPathNotLaunchable
		}
		s.logInstallReceipt(commandID, outcome, detail)
		return outcome, refuse("install", seam.RefusalDependencyUnavailable, detail, nil)
	}
	outcome.NpmPath = npmPath
	if progress != nil {
		progress(StateRunning)
	}
	s.log.Info("claude code install starting", "module", string(seam.ModuleClaudeCode),
		"command_id", commandID, "command_line", InstallCommandLine, "npm_path", npmPath,
		"timeout_seconds", int(InstallTimeout/time.Second), "workdir", s.workdir)

	started := s.now()
	runCtx, cancel := context.WithTimeout(ctx, InstallTimeout)
	defer cancel()
	result, runErr := s.exec.Run(runCtx, toolsexec.Params{
		Command:        npmPath,
		Args:           []string{"install", "-g", InstallPackage},
		Workdir:        s.workdir,
		TimeoutSeconds: int(InstallTimeout / time.Second),
	})
	outcome.DurationMS = s.now().Sub(started).Milliseconds()
	outcome.ExitCode = result.ExitCode
	outcome.ObservedAt = s.now().UTC().Format(time.RFC3339Nano)

	// The program this host can now see is the authority on whether the install
	// landed, not the exit code alone: it is re-observed either way.
	if path, ok := s.locate(seam.CredentialSourceKindClaudeExecutable); ok {
		outcome.ClaudePath, outcome.ClaudeFound = path, true
	}
	if err := installRefusal(result, runErr); err != nil {
		var typed *Error
		_ = errors.As(err, &typed)
		detail := DetailInstallExitNonzero
		if typed != nil {
			detail = typed.Detail
		}
		s.logInstallReceipt(commandID, outcome, detail)
		return outcome, err
	}
	if !outcome.ClaudeFound {
		s.logInstallReceipt(commandID, outcome, DetailClaudeAbsent)
		return outcome, refuse("install", seam.RefusalDependencyUnavailable, DetailClaudeAbsent, nil)
	}
	outcome.State = StateDone
	s.logInstallReceipt(commandID, outcome, "")
	return outcome, nil
}

// installRefusal classifies one finished run. A timeout, a cancellation, a
// launch failure, and a nonzero exit are four different refusals and stay four
// here; nothing reads the process's output to decide.
func installRefusal(result toolsexec.Result, runErr error) error {
	switch {
	case runErr != nil:
		return refuse("install", seam.RefusalDependencyUnavailable, DetailExecUnavailable, runErr)
	case result.ErrorCode == "ERR-TOOL-TIMEOUT":
		return refuse("install", seam.RefusalDeadlineExceeded, DetailInstallTimedOut, nil)
	case result.ErrorCode == "ERR-TOOL-CANCELLED":
		return refuse("install", seam.RefusalCancelled, DetailInstallCancelled, nil)
	case result.ExitCode != 0:
		return refuse("install", seam.RefusalInternalError, DetailInstallExitNonzero, nil)
	}
	return nil
}

// logInstallReceipt writes the durable receipt: the exit code and the resolved
// claude path, a required durable operation receipt, available
// without any --debug selection. It carries no command output and no credential.
func (s *Setup) logInstallReceipt(commandID string, outcome InstallOutcome, detail string) {
	s.log.Info("claude code install receipt", "module", string(seam.ModuleClaudeCode), "receipt", true,
		"command_id", commandID, "state", string(outcome.State), "command_line", InstallCommandLine,
		"exit_code", outcome.ExitCode, "npm_path", outcome.NpmPath,
		"claude_found", outcome.ClaudeFound, "claude_path", outcome.ClaudePath,
		"duration_ms", outcome.DurationMS, "observed_at", outcome.ObservedAt, "cause_detail", detail)
}
