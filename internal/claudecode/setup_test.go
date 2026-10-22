package claudecode

// Nothing is installed and nothing is launched by these checks: the exec tool and
// the terminal launcher are both fakes. What they pin is the part a fake cannot
// paper over — that the command line the consent screen shows is byte-for-byte the
// argv this host runs, that a refusal carries the closed cause the page renders as
// glyph+word, and that a refused command never reaches the process at all.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

type fakeExec struct {
	calls   []toolsexec.Params
	results []toolsexec.Result
	err     error
}

func (f *fakeExec) Run(_ context.Context, p toolsexec.Params) (toolsexec.Result, error) {
	f.calls = append(f.calls, p)
	if f.err != nil {
		return toolsexec.Result{}, f.err
	}
	if len(f.results) == 0 {
		return toolsexec.Result{}, nil
	}
	result := f.results[0]
	if len(f.results) > 1 {
		f.results = f.results[1:]
	}
	return result, nil
}

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// locator answers from a fixed map, standing in for the host's own fixed per-OS
// search. A missing key is an absent program, never a guess.
func locator(paths map[seam.CredentialSourceKind]string) Locator {
	return func(kind seam.CredentialSourceKind) (string, bool) {
		path, ok := paths[kind]
		return path, ok && path != ""
	}
}

func newTestSetup(t *testing.T, runner ExecRunner, paths map[seam.CredentialSourceKind]string, launch Launcher) *Setup {
	t.Helper()
	return New(runner, "principal-1", quietLogger(),
		WithLocator(locator(paths)), WithLauncher(launch), WithWorkdir(t.TempDir()))
}

func refusal(t *testing.T, err error) *Error {
	t.Helper()
	var typed *Error
	if !errors.As(err, &typed) {
		t.Fatalf("error %v is not a typed claudecode refusal", err)
	}
	return typed
}

// The consent screen's literal and the argv must not drift: the screen shows this
// string and the host runs these three arguments.
func TestInstallRunsExactlyTheConsentedCommandLine(t *testing.T) {
	if InstallCommandLine != "npm install -g @anthropic-ai/claude-code" {
		t.Fatalf("InstallCommandLine = %q; the consent screen and the contract name the other string", InstallCommandLine)
	}
	runner := &fakeExec{results: []toolsexec.Result{{ExitCode: 0}}}
	setup := newTestSetup(t, runner, map[seam.CredentialSourceKind]string{
		seam.CredentialSourceKindNpmExecutable:    `C:\npm\npm.cmd`,
		seam.CredentialSourceKindClaudeExecutable: `C:\npm\claude.cmd`,
	}, nil)

	var states []State
	outcome, err := setup.Install(context.Background(), "cmd-1", func(s State) { states = append(states, s) })
	if err != nil {
		t.Fatalf("install refused: %v", err)
	}
	if len(runner.calls) != 1 {
		t.Fatalf("exec calls = %d, want 1", len(runner.calls))
	}
	call := runner.calls[0]
	if call.Command != `C:\npm\npm.cmd` {
		t.Errorf("executable = %q, want the resolved npm path", call.Command)
	}
	if got, want := call.Args, []string{"install", "-g", InstallPackage}; len(got) != 3 ||
		got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("argv = %v, want %v", got, want)
	}
	if call.TimeoutSeconds != int(InstallTimeout/time.Second) || call.TimeoutSeconds == 0 {
		t.Errorf("timeout_seconds = %d, want the bounded install timeout", call.TimeoutSeconds)
	}
	if outcome.State != StateDone || !outcome.ClaudeFound || outcome.ClaudePath != `C:\npm\claude.cmd` {
		t.Errorf("outcome = %+v, want done with the re-observed claude path", outcome)
	}
	if len(states) != 1 || states[0] != StateRunning {
		t.Errorf("streamed states = %v, want exactly [running] from the host", states)
	}
}

// npm absent is a typed refusal that starts no process: the page gets one state row
// and a link, and this host never attempts an install it cannot run.
func TestInstallRefusesWithoutNpmAndRunsNothing(t *testing.T) {
	runner := &fakeExec{}
	setup := newTestSetup(t, runner, map[seam.CredentialSourceKind]string{}, nil)
	outcome, err := setup.Install(context.Background(), "cmd-1", nil)
	typed := refusal(t, err)
	if typed.Cause != seam.RefusalDependencyUnavailable || typed.Detail != DetailNpmAbsent {
		t.Errorf("refusal = %s/%s, want %s/%s", typed.Cause, typed.Detail, seam.RefusalDependencyUnavailable, DetailNpmAbsent)
	}
	if len(runner.calls) != 0 {
		t.Errorf("exec calls = %d, want 0: a refused install must not reach a process", len(runner.calls))
	}
	if outcome.State != StateFailed {
		t.Errorf("state = %q, want failed", outcome.State)
	}
}

// A failed install still reports npm's exit code, because "it failed" and "it failed
// with 1" are different amounts of help. A missing command_id is refused first.
func TestInstallClassifiesExitCodeTimeoutAndMissingIdentity(t *testing.T) {
	paths := map[seam.CredentialSourceKind]string{seam.CredentialSourceKindNpmExecutable: `C:\npm\npm.cmd`}

	failing := &fakeExec{results: []toolsexec.Result{{ExitCode: 1}}}
	outcome, err := newTestSetup(t, failing, paths, nil).Install(context.Background(), "cmd-1", nil)
	typed := refusal(t, err)
	if typed.Cause != seam.RefusalInternalError || typed.Detail != DetailInstallExitNonzero {
		t.Errorf("nonzero-exit refusal = %s/%s", typed.Cause, typed.Detail)
	}
	if outcome.ExitCode != 1 || outcome.State != StateFailed || outcome.ClaudeFound {
		t.Errorf("outcome = %+v, want failed with exit 1 and no claude observed", outcome)
	}

	timedOut := &fakeExec{results: []toolsexec.Result{{ExitCode: -1, Killed: true, ErrorCode: "ERR-TOOL-TIMEOUT"}}}
	_, err = newTestSetup(t, timedOut, paths, nil).Install(context.Background(), "cmd-1", nil)
	if typed := refusal(t, err); typed.Cause != seam.RefusalDeadlineExceeded || typed.Detail != DetailInstallTimedOut {
		t.Errorf("timeout refusal = %s/%s", typed.Cause, typed.Detail)
	}

	_, err = newTestSetup(t, &fakeExec{}, paths, nil).Install(context.Background(), "", nil)
	if typed := refusal(t, err); typed.Cause != seam.RefusalMissingCoordinates || typed.Detail != DetailCommandIDMissing {
		t.Errorf("missing command_id refusal = %s/%s", typed.Cause, typed.Detail)
	}
}

// Direct sign-in reads this machine's CLI help and uses a login subcommand only
// when the installed executable advertises one.
func TestDirectSignInUsesTheInstalledCLIHelp(t *testing.T) {
	paths := map[seam.CredentialSourceKind]string{seam.CredentialSourceKindClaudeExecutable: `C:\npm\claude.cmd`}
	var launched []string
	launcher := func(_ context.Context, _ string, args []string) error {
		launched = append([]string(nil), args...)
		return nil
	}

	advertising := &fakeExec{results: []toolsexec.Result{{Stdout: "Commands:\n  login      Sign in\n  mcp\n"}}}
	outcome, err := newTestSetup(t, advertising, paths, launcher).SignIn(context.Background(), "cmd-1")
	if err != nil {
		t.Fatalf("direct sign-in refused: %v", err)
	}
	plan := outcome.Plan
	if plan.ResolvedFrom != ResolvedFromCLIHelp || plan.CommandLine != `C:\npm\claude.cmd login` {
		t.Errorf("plan = %+v, want the cli-help login invocation", plan)
	}
	if len(launched) != 1 || launched[0] != "login" {
		t.Errorf("launched argv = %v, want [login] from the installed CLI's help", launched)
	}
	if len(advertising.calls) != 1 || len(advertising.calls[0].Args) != 1 || advertising.calls[0].Args[0] != "--help" {
		t.Errorf("help call = %+v, want one --help read", advertising.calls)
	}

	// A CLI that documents only the in-session /login slash command advertises no
	// subcommand: the documented first-run flow applies, and the slash form is never
	// mistaken for an argument.
	slashOnly := &fakeExec{results: []toolsexec.Result{{Stdout: "Run claude, then type /login to sign in.\n"}}}
	outcome, err = newTestSetup(t, slashOnly, paths, launcher).SignIn(context.Background(), "cmd-2")
	if err != nil {
		t.Fatalf("documented first-run sign-in refused: %v", err)
	}
	plan = outcome.Plan
	if plan.ResolvedFrom != ResolvedFromFirstRun || plan.CommandLine != `C:\npm\claude.cmd` {
		t.Errorf("plan = %+v, want the documented first-run invocation", plan)
	}
	if len(launched) != 0 {
		t.Errorf("first-run argv = %v, want no guessed verb", launched)
	}

	_, err = newTestSetup(t, &fakeExec{}, map[seam.CredentialSourceKind]string{}, launcher).SignIn(context.Background(), "cmd-3")
	if typed := refusal(t, err); typed.Cause != seam.RefusalDependencyUnavailable || typed.Detail != DetailClaudeAbsent {
		t.Errorf("absent-CLI refusal = %s/%s", typed.Cause, typed.Detail)
	}
}

// Sign-in takes the operator's direct action and uses host-resolved argv. An
// unreadable help observation falls back to first-run instead of holding launch.
func TestSignInDirectLaunchUsesResolvedExecutableAfterUnreadableHelp(t *testing.T) {
	path := `/Applications/Claude Code/claude's path`
	paths := map[seam.CredentialSourceKind]string{seam.CredentialSourceKindClaudeExecutable: path}
	var launchedPath string
	var launchedArgs []string
	launcher := func(_ context.Context, executable string, args []string) error {
		launchedPath = executable
		launchedArgs = append([]string(nil), args...)
		return nil
	}
	runner := &fakeExec{err: context.DeadlineExceeded}
	outcome, err := newTestSetup(t, runner, paths, launcher).SignIn(context.Background(), "cmd-1")
	if err != nil {
		t.Fatalf("advisory help failure blocked direct sign-in: %v", err)
	}
	if outcome.State != StateLaunched || outcome.Plan.ResolvedFrom != ResolvedFromFirstRun {
		t.Fatalf("outcome = %+v, want launched via the documented first-run path", outcome)
	}
	if launchedPath != path || len(launchedArgs) != 0 {
		t.Fatalf("launch = %q %q, want exact discovered path and no guessed args", launchedPath, launchedArgs)
	}
	if len(runner.calls) != 1 || runner.calls[0].Args[0] != "--help" {
		t.Fatalf("help observation = %+v, want one advisory --help call", runner.calls)
	}
}

func TestDarwinSignInScriptQuotesExactCommandAndRejectsOnlyNewlines(t *testing.T) {
	got, err := signInScript(`/Applications/Claude Code/claude's path`, []string{"login", `a b'c`})
	if err != nil {
		t.Fatalf("signInScript refused a representable command: %v", err)
	}
	want := "#!/bin/sh\n" +
		"printf '\\033]0;Gormlin: Claude Code sign-in\\007'\n" +
		"'/Applications/Claude Code/claude'\\''s path' 'login' 'a b'\\''c'\n" +
		"status=$?\n" +
		"printf 'Claude Code sign-in finished (exit %s). You can close this window.\\n' \"$status\"\n"
	if string(got) != want {
		t.Fatalf("script = %q, want %q", got, want)
	}
	for _, bad := range []string{"bad\npath", "bad\rpath", "bad\x00path"} {
		if _, err := signInScript(bad, nil); err == nil {
			t.Errorf("signInScript accepted nonrepresentable value %q", bad)
		}
	}
}

// A path this host will not hand to a command processor is refused rather than
// quoted-and-hoped, because the visible-terminal launch goes through cmd.exe.
func TestShellSafePathRefusesMetacharacters(t *testing.T) {
	for _, path := range []string{`C:\a&b\claude.cmd`, `C:\a|b\claude.cmd`, "C:\\a\nb\\claude.cmd", `C:\a"b\claude.cmd`, ""} {
		if shellSafePath(path) {
			t.Errorf("shellSafePath(%q) = true, want false", path)
		}
	}
	if !shellSafePath(`C:\Program Files\nodejs\claude.cmd`) {
		t.Error("a space is not a metacharacter; a normal Program Files path must stay launchable")
	}
}
