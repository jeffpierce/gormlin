package seam

// Wire shapes of contracts/catalog/claude-code-setup.v1.md: the two commands
// that install the Claude Code CLI through npm (explicit consent) and launch its
// sign-in. Neither reads, holds or logs the credential the CLI writes.

// Install carries command, event (progress) and reply; sign-in carries command
// and reply.
const (
	ClaudeCodeInstallSchema = "gormlin.claude-code.install.v1"
	ClaudeCodeSignInSchema  = "gormlin.claude-code.signin.v1"
)

// ClaudeCodeInstallPackage and ClaudeCodeInstallCommandLine are the single
// authoritative definition of what the install runs. The page shows the command
// line as consent and echoes it back; the bridge compares against this constant.
const (
	ClaudeCodeInstallPackage     = "@anthropic-ai/claude-code"
	ClaudeCodeInstallCommandLine = "npm install -g " + ClaudeCodeInstallPackage
)

// ClaudeCodeInstallState is the install progress vocabulary:
// starting, running, then done or failed.
type ClaudeCodeInstallState string

const (
	ClaudeCodeInstallStarting ClaudeCodeInstallState = "starting"
	ClaudeCodeInstallRunning  ClaudeCodeInstallState = "running"
	ClaudeCodeInstallDone     ClaudeCodeInstallState = "done"
	ClaudeCodeInstallFailed   ClaudeCodeInstallState = "failed"
)

// ClaudeCodeSignInState is the sign-in launch result. Launched asserts exactly
// one thing: the visible launcher was invoked, never that anyone signed in.
type ClaudeCodeSignInState string

const (
	ClaudeCodeSignInLaunched ClaudeCodeSignInState = "launched"
	ClaudeCodeSignInFailed   ClaudeCodeSignInState = "failed"
)

// ClaudeCodeSignInResolution says how the sign-in invocation was decided.
// cli-help is the stronger claim: the installed CLI advertised a login
// subcommand. documented-first-run is the weaker one and must not be upgraded.
type ClaudeCodeSignInResolution string

const (
	ClaudeCodeResolvedFromCLIHelp  ClaudeCodeSignInResolution = "cli-help"
	ClaudeCodeResolvedFromFirstRun ClaudeCodeSignInResolution = "documented-first-run"
)

// ClaudeCodeInstallCommand is the install request body: an identity for this run
// and the exact command line the page showed the user.
type ClaudeCodeInstallCommand struct {
	CommandID            string `json:"command_id"`
	ConsentedCommandLine string `json:"consented_command_line"`
}

// ClaudeCodeSignInCommand sends only a caller-generated command identity.
type ClaudeCodeSignInCommand struct {
	CommandID string `json:"command_id"`
}

// ClaudeCodeInstallReply is one install outcome, and also the progress event
// body: an event carries State and the identity fields and leaves the rest zero.
// It carries no command output, only the exit code and the re-observed program.
type ClaudeCodeInstallReply struct {
	SchemaVersion string                 `json:"schema_version"`
	CommandID     string                 `json:"command_id"`
	State         ClaudeCodeInstallState `json:"state"`
	CommandLine   string                 `json:"command_line"`
	ExitCode      int                    `json:"exit_code"`
	NpmPath       string                 `json:"npm_path,omitempty"`
	ClaudePath    string                 `json:"claude_path,omitempty"`
	ClaudeFound   bool                   `json:"claude_found"`
	DurationMS    int64                  `json:"duration_ms"`
	CauseType     RefusalCause           `json:"cause_type,omitempty"`
	ObservedAt    string                 `json:"observed_at"`
}

// ClaudeCodeSignInReply reports the launch observation, not authentication.
type ClaudeCodeSignInReply struct {
	SchemaVersion string                     `json:"schema_version"`
	CommandID     string                     `json:"command_id,omitempty"`
	State         ClaudeCodeSignInState      `json:"state"`
	CommandLine   string                     `json:"command_line,omitempty"`
	ResolvedFrom  ClaudeCodeSignInResolution `json:"resolved_from,omitempty"`
	ClaudePath    string                     `json:"claude_path,omitempty"`
	CauseType     RefusalCause               `json:"cause_type,omitempty"`
	ObservedAt    string                     `json:"observed_at"`
}
