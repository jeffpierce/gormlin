package bridge

// route_claude_code.go -- the two actions of
// contracts/catalog/claude-code-setup.v1.md, which exist because of Jeff's 12:49
// ruling of 2026-09-21: the Claude subscription route is the Claude Code sign-in
// file, so when nobody is signed in the app offers to install the CLI through npm
// with explicit consent, then launch sign-in directly from the operator action.
//
// Installation consent is a REQUEST FIELD here, not a UI convention. The page
// must echo the exact command line it showed the user, and this route compares it
// against the authoritative value before anything is started:
//
//   - install: the fixed literal claudecode.InstallCommandLine. The page holds
//     that string because it is a constant of the contract, not a machine fact.
//   - sign-in: the page sends only a command identity; the host resolves the
//     installed executable and advisory login command at use.
//
// Sign-in is a direct operator action; it does not ask the page to echo a
// host-resolved command line. Installation still requires its explicit consent.
//
// Nothing in this file touches a credential. The install's outcome and the
// sign-in's outcome are both learned by reading gormlin.credential-discovery.v1
// again: its claude-executable row after an install, its claude-signin-file row
// after a sign-in.

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/claudecode"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Install carries command, event (progress) and reply; sign-in carries command
// and reply.
const (
	SchemaClaudeCodeInstall = "gormlin.claude-code.install.v1"
	SchemaClaudeCodeSignIn  = "gormlin.claude-code.signin.v1"
)

// claudeCodeInstallDeadline bounds the whole admitted install, outside the inner
// process timeout the host applies, so a wedged launch still ends.
const claudeCodeInstallDeadline = 10 * time.Minute

func init() {
	schemaTable[KindCommand][SchemaClaudeCodeInstall] = struct{}{}
	schemaTable[KindEvent][SchemaClaudeCodeInstall] = struct{}{}
	schemaTable[KindReply][SchemaClaudeCodeInstall] = struct{}{}
	schemaTable[KindCommand][SchemaClaudeCodeSignIn] = struct{}{}
	schemaTable[KindReply][SchemaClaudeCodeSignIn] = struct{}{}
}

// claudeCodeCommand is the install request body: an identity for this run and the
// exact command line the page showed the user.
type claudeCodeCommand struct {
	CommandID            string `json:"command_id"`
	ConsentedCommandLine string `json:"consented_command_line"`
}

// ClaudeCodeInstallReply is one install outcome, plus the progress event body: an
// event carries State and the identity fields and leaves the rest zero.
type ClaudeCodeInstallReply struct {
	SchemaVersion string            `json:"schema_version"`
	CommandID     string            `json:"command_id"`
	State         string            `json:"state"`
	CommandLine   string            `json:"command_line"`
	ExitCode      int               `json:"exit_code"`
	NpmPath       string            `json:"npm_path,omitempty"`
	ClaudePath    string            `json:"claude_path,omitempty"`
	ClaudeFound   bool              `json:"claude_found"`
	DurationMS    int64             `json:"duration_ms"`
	CauseType     seam.RefusalCause `json:"cause_type,omitempty"`
	ObservedAt    string            `json:"observed_at"`
}

// ClaudeCodeSignInReply reports the launch observation, not authentication.
// launched asserts exactly one thing: the process was launched.
type ClaudeCodeSignInReply struct {
	SchemaVersion string            `json:"schema_version"`
	CommandID     string            `json:"command_id,omitempty"`
	State         string            `json:"state"`
	CommandLine   string            `json:"command_line,omitempty"`
	ResolvedFrom  string            `json:"resolved_from,omitempty"`
	ClaudePath    string            `json:"claude_path,omitempty"`
	CauseType     seam.RefusalCause `json:"cause_type,omitempty"`
	ObservedAt    string            `json:"observed_at"`
}

// routeClaudeCodeInstall admits one consented install.
func (r *Router) routeClaudeCodeInstall(env Envelope, deps Deps, log *slog.Logger) {
	if !discoveryEndpointReady(deps) {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Claude Code setup is unavailable for this host endpoint.", seam.RefusalDependencyUnavailable, log)
		return
	}
	if env.Kind != KindCommand {
		r.replyErrorCause(env, seam.CodeBridgeUnknownSchema, "Installing Claude Code accepts a command message.", seam.RefusalUnknownSchema, log)
		return
	}
	command, ok := r.decodeClaudeCodeCommand(env, "Installing Claude Code", log)
	if !ok {
		return
	}
	if command.ConsentedCommandLine != claudecode.InstallCommandLine {
		log.Warn("bridge: claude code install consent mismatch", "command_id", command.CommandID,
			"cause_type", string(seam.RefusalPolicyHold))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified,
			"Installing Claude Code requires consent naming the exact command line the screen showed.",
			seam.RefusalPolicyHold, log)
		return
	}
	if deps.ClaudeCodeInstall == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "This host cannot install Claude Code.", seam.RefusalCapabilityNotWired, log)
		return
	}
	log.Info("bridge: claude code install received", "command_id", command.CommandID,
		"command_line", claudecode.InstallCommandLine)
	// A recovery slot, not a lane job: an npm install runs for minutes and the
	// command lane's single drainer must stay free for chat and cancellation.
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		r.runClaudeCodeInstall(ctx, env, deps.ClaudeCodeInstall, command.CommandID, log)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// runClaudeCodeInstall streams the state row and replies with the receipt. starting
// is posted before anything runs, running when the host observed the process about
// to start, and the terminal state arrives as both an event and the reply, so a
// page that renders only events and a page that awaits the reply both see the end.
func (r *Router) runClaudeCodeInstall(ctx context.Context, env Envelope, handler ClaudeCodeInstallHandler,
	commandID string, log *slog.Logger) {
	runCtx, cancel := context.WithTimeout(ctx, claudeCodeInstallDeadline)
	defer cancel()
	r.postInstallState(env, commandID, string(claudecode.StateStarting), log)
	outcome, err := handler(runCtx, commandID, func(state string) {
		r.postInstallState(env, commandID, state, log)
	})
	reply := ClaudeCodeInstallReply{SchemaVersion: SchemaClaudeCodeInstall, CommandID: commandID,
		State: string(claudecode.StateDone), CommandLine: claudecode.InstallCommandLine,
		ExitCode: outcome.ExitCode, NpmPath: outcome.NpmPath, ClaudePath: outcome.ClaudePath,
		ClaudeFound: outcome.ClaudeFound, DurationMS: outcome.DurationMS,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	if err != nil {
		reply.State, reply.CauseType = string(claudecode.StateFailed), claudeCodeCause(err)
	}
	log.Info("bridge: claude code install observed", "command_id", commandID, "state", reply.State,
		"exit_code", reply.ExitCode, "claude_found", reply.ClaudeFound, "claude_path", reply.ClaudePath,
		"cause_type", string(reply.CauseType), "duration_ms", reply.DurationMS)
	r.postInstallState(env, commandID, reply.State, log)
	kind, payload := Outbound(KindReply, SchemaClaudeCodeInstall, env.CorrelationID, reply)
	r.post(kind, payload, env.CorrelationID)
}

// postInstallState posts one progress event on the existing event route. It carries
// the state word and the identity fields only.
func (r *Router) postInstallState(env Envelope, commandID, state string, log *slog.Logger) {
	kind, payload := Outbound(KindEvent, SchemaClaudeCodeInstall, env.CorrelationID,
		ClaudeCodeInstallReply{SchemaVersion: SchemaClaudeCodeInstall, CommandID: commandID,
			State: state, CommandLine: claudecode.InstallCommandLine,
			ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	log.Debug("bridge: claude code install state", "command_id", commandID, "state", state)
	r.post(kind, payload, env.CorrelationID)
}

// decodeClaudeCodeCommand decodes and qualifies the install body. A missing
// identity or consent field is refused before any host call.
func (r *Router) decodeClaudeCodeCommand(env Envelope, subject string, log *slog.Logger) (claudeCodeCommand, bool) {
	var command claudeCodeCommand
	if !decodeDiscovery(env.Payload, &command) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, subject+" takes one command_id and one consented_command_line.", seam.RefusalMalformedRequest, log)
		return command, false
	}
	if command.CommandID == "" {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, subject+" requires a command_id.", seam.RefusalMissingCoordinates, log)
		return command, false
	}
	if command.ConsentedCommandLine == "" {
		log.Warn("bridge: claude code consent absent", "command_id", command.CommandID,
			"cause_type", string(seam.RefusalMissingCoordinates))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, subject+" requires the exact command line the screen showed, as consent.", seam.RefusalMissingCoordinates, log)
		return command, false
	}
	return command, true
}

// claudeCodeCause classifies one setup refusal. It prefers what a host typed error
// already classified, then the RefusalCause() a claudecode.Error carries, so a
// refusal reaches the page as one glyph+word. An error that classifies nothing is
// internal-error rather than silence.
func claudeCodeCause(err error) seam.RefusalCause {
	if err == nil {
		return seam.RefusalUnclassified
	}
	if cause := typedRefusal(err); cause != seam.RefusalUnclassified {
		return cause
	}
	var carrier interface{ RefusalCause() seam.RefusalCause }
	if errors.As(err, &carrier) {
		if cause := carrier.RefusalCause().Wire(); cause != seam.RefusalUnclassified {
			return cause
		}
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return seam.RefusalDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return seam.RefusalCancelled
	}
	return seam.RefusalInternalError
}
