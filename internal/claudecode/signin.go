package claudecode

import (
	"bufio"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// How the sign-in invocation was decided. ResolvedFromCLIHelp means this machine's
// installed claude advertised a login subcommand in its own --help output;
// ResolvedFromFirstRun means it did not, so the documented first-run flow applies:
// the CLI is launched and signs the user in itself (or they type /login in it).
const (
	ResolvedFromCLIHelp  = "cli-help"
	ResolvedFromFirstRun = "documented-first-run"
)

// SignInPlan is the exact invocation this host resolved for the visible launcher.
type SignInPlan struct {
	CommandLine  string   `json:"command_line"`
	ResolvedFrom string   `json:"resolved_from"`
	ClaudePath   string   `json:"claude_path"`
	Arguments    []string `json:"arguments"`
	ObservedAt   string   `json:"observed_at"`
}

// SignInOutcome is one launch. State is StateLaunched or StateFailed, and
// StateLaunched asserts exactly one thing: the process was launched. It is not a
// claim that anyone signed in, and nothing here reads the credentials the CLI
// writes — a later gormlin.credential-discovery.v1 read is how the page learns the
// outcome.
type SignInOutcome struct {
	State State
	Plan  SignInPlan
}

// resolveSignInPlan resolves the installed CLI's own login invocation. Help is
// advisory: an unreadable or slow read falls back to the documented first-run
// invocation and cannot become a refusal before the operator's explicit action.
func (s *Setup) resolveSignInPlan(ctx context.Context) (SignInPlan, error) {
	if s == nil {
		return SignInPlan{}, refuse("signin-plan", seam.RefusalCapabilityNotWired, DetailExecUnavailable, nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	path, found := s.locate(seam.CredentialSourceKindClaudeExecutable)
	switch {
	case !found:
		return SignInPlan{}, refuse("signin-plan", seam.RefusalDependencyUnavailable, DetailClaudeAbsent, nil)
	}
	plan := SignInPlan{ClaudePath: path, ResolvedFrom: ResolvedFromFirstRun, Arguments: []string{},
		ObservedAt: s.now().UTC().Format(time.RFC3339Nano)}
	if s.cliAdvertisesLogin(ctx, path) {
		plan.ResolvedFrom, plan.Arguments = ResolvedFromCLIHelp, []string{"login"}
	}
	plan.CommandLine = renderCommandLine(path, plan.Arguments...)
	s.log.Info("claude code signin plan observed", "module", string(seam.ModuleClaudeCode),
		"claude_path", path, "resolved_from", plan.ResolvedFrom, "command_line", plan.CommandLine)
	return plan, nil
}

// SignIn resolves and launches a visible terminal directly from the operator's
// explicit action. The page supplies only the command identity; the executable and
// argv come from host discovery and the installed CLI's advisory help.
func (s *Setup) SignIn(ctx context.Context, commandID string) (SignInOutcome, error) {
	if s == nil {
		return SignInOutcome{State: StateFailed}, refuse("signin", seam.RefusalCapabilityNotWired, DetailExecUnavailable, nil)
	}
	if commandID == "" {
		return SignInOutcome{State: StateFailed}, refuse("signin", seam.RefusalMissingCoordinates, DetailCommandIDMissing, nil)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	plan, err := s.resolveSignInPlan(ctx)
	if err != nil {
		s.logSignInReceipt(commandID, SignInOutcome{State: StateFailed}, causeDetail(err))
		return SignInOutcome{State: StateFailed}, err
	}
	if s.launch == nil {
		s.logSignInReceipt(commandID, SignInOutcome{State: StateFailed, Plan: plan}, DetailLauncherAbsent)
		return SignInOutcome{State: StateFailed, Plan: plan},
			refuse("signin", seam.RefusalDependencyUnavailable, DetailLauncherAbsent, nil)
	}
	if err := s.launch(ctx, plan.ClaudePath, plan.Arguments); err != nil {
		s.logSignInReceipt(commandID, SignInOutcome{State: StateFailed, Plan: plan}, causeDetail(err))
		return SignInOutcome{State: StateFailed, Plan: plan}, err
	}
	outcome := SignInOutcome{State: StateLaunched, Plan: plan}
	s.logSignInReceipt(commandID, outcome, "")
	return outcome, nil
}

// cliAdvertisesLogin reads the installed CLI's own --help and reports whether it
// lists a `login` subcommand. It is a bounded local read of the program's help
// text: no credential can appear in it, no page supplied the path, and an
// unreadable or slow help is simply "not advertised" — never an assumed verb.
func (s *Setup) cliAdvertisesLogin(ctx context.Context, path string) bool {
	if s.exec == nil {
		return false
	}
	helpCtx, cancel := context.WithTimeout(ctx, helpTimeout)
	defer cancel()
	result, err := s.exec.Run(helpCtx, toolsexec.Params{Command: path, Args: []string{"--help"},
		Workdir: s.workdir, TimeoutSeconds: int(helpTimeout / time.Second)})
	if err != nil || result.ErrorCode != "" {
		s.log.Debug("claude code cli help unreadable", "module", string(seam.ModuleClaudeCode),
			"claude_path", path, "cause_detail", DetailHelpUnreadable, "error_code", result.ErrorCode)
		return false
	}
	advertised := helpListsLoginSubcommand(result.Stdout) || helpListsLoginSubcommand(result.Stderr)
	s.log.Debug("claude code cli help observed", "module", string(seam.ModuleClaudeCode),
		"claude_path", path, "exit_code", result.ExitCode, "login_subcommand", advertised)
	return advertised
}

// helpListsLoginSubcommand scans help text for a line that INTRODUCES a login
// subcommand — the first token of the line is exactly "login". It deliberately
// does not match "/login" (the CLI's in-session slash command, which is not an
// argument) or any prose mentioning the word, and it never records the text it
// read. The scan is bounded in both bytes and lines.
func helpListsLoginSubcommand(help string) bool {
	if help == "" {
		return false
	}
	if len(help) > helpScanBytes {
		help = help[:helpScanBytes]
	}
	scanner := bufio.NewScanner(strings.NewReader(help))
	scanner.Buffer(make([]byte, 0, 8<<10), 8<<10)
	for line := 0; line < helpScanLines && scanner.Scan(); line++ {
		fields := strings.Fields(scanner.Text())
		if len(fields) > 0 && fields[0] == "login" {
			return true
		}
	}
	return false
}

// logSignInReceipt writes the durable receipt. It records that a launch was
// attempted and what was launched; it records nothing about the sign-in itself,
// because this host never observes that.
func (s *Setup) logSignInReceipt(commandID string, outcome SignInOutcome, detail string) {
	s.log.Info("claude code signin receipt", "module", string(seam.ModuleClaudeCode), "receipt", true,
		"command_id", commandID, "state", string(outcome.State),
		"command_line", outcome.Plan.CommandLine, "resolved_from", outcome.Plan.ResolvedFrom,
		"claude_path", outcome.Plan.ClaudePath, "observed_at", outcome.Plan.ObservedAt,
		"cause_detail", detail)
}

// causeDetail reads the closed Detail token off a typed refusal, so a receipt
// names the same word the reply's cause_type classifies.
func causeDetail(err error) string {
	var typed *Error
	if errors.As(err, &typed) && typed != nil {
		return typed.Detail
	}
	return DetailExecUnavailable
}
