package bridge

import (
	"context"
)

// ClaudeCodeInstallOutcome is what one install run did. It carries no command
// output: a package manager's stdout is arbitrary text, so the exit code and the
// program this host can now see are the whole observation.
type ClaudeCodeInstallOutcome struct {
	ExitCode    int
	NpmPath     string
	ClaudePath  string
	ClaudeFound bool
	DurationMS  int64
}

// ClaudeCodeSignInPlan is the host-observed invocation launched by the explicit
// sign-in action. It is not authentication or credential-discovery evidence.
type ClaudeCodeSignInPlan struct {
	CommandLine  string
	ResolvedFrom string
	ClaudePath   string
}

// The two host callbacks. Nil is a valid, unwired state for either and is refused
// with capability-not-wired, never a fabricated outcome. progress is called with
// one state word when the host observes that state.
type (
	ClaudeCodeInstallHandler func(ctx context.Context, commandID string, progress func(string)) (ClaudeCodeInstallOutcome, error)
	ClaudeCodeSignInHandler  func(ctx context.Context, commandID string) (ClaudeCodeSignInPlan, error)
)

// NativeFilePickHandler opens the host's own picker for one purpose and returns
// the absolute path the operator chose. cancelled is an ordinary outcome, not a
// failure. A returned error may carry a closed refusal classification through a
// RefusalCause() method; one that does not is reported as internal-error. A nil
// handler is a valid, unwired state -- the join composes it in cmd/gormlin -- and
// is reported as capability-not-wired.
type NativeFilePickSelection struct {
	Path             string
	InstallationPath string
}

type NativeFilePickHandler func(ctx context.Context, purpose string) (selection NativeFilePickSelection, cancelled bool, err error)
