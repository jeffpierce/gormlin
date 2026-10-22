package bridge

// route_claude_code_signin.go admits the operator's direct visible sign-in action.

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/claudecode"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const claudeCodeSignInDeadline = 60 * time.Second

type claudeCodeSignInCommand struct {
	CommandID string `json:"command_id"`
}

func (r *Router) routeClaudeCodeSignIn(env Envelope, deps Deps, log *slog.Logger) {
	if !discoveryEndpointReady(deps) {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Claude Code sign-in is unavailable for this host endpoint.", seam.RefusalDependencyUnavailable, log)
		return
	}
	if env.Kind != KindCommand {
		r.replyErrorCause(env, seam.CodeBridgeUnknownSchema,
			"Claude Code sign-in accepts a command message.", seam.RefusalUnknownSchema, log)
		return
	}
	var command claudeCodeSignInCommand
	if !decodeDiscovery(env.Payload, &command) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified,
			"Claude Code sign-in takes one command_id.", seam.RefusalMalformedRequest, log)
		return
	}
	if command.CommandID == "" {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified,
			"Claude Code sign-in requires a command_id.", seam.RefusalMissingCoordinates, log)
		return
	}
	if deps.ClaudeCodeSignIn == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"This host cannot launch the Claude Code sign-in.", seam.RefusalCapabilityNotWired, log)
		return
	}
	log.Info("bridge: claude code signin received", "command_id", command.CommandID)
	accepted, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		launchCtx, cancel := context.WithTimeout(ctx, claudeCodeSignInDeadline)
		defer cancel()
		plan, err := deps.ClaudeCodeSignIn(launchCtx, command.CommandID)
		reply := ClaudeCodeSignInReply{SchemaVersion: SchemaClaudeCodeSignIn,
			CommandID: command.CommandID, State: string(claudecode.StateLaunched),
			CommandLine: plan.CommandLine, ResolvedFrom: plan.ResolvedFrom,
			ClaudePath: plan.ClaudePath, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		if err != nil {
			reply.State = string(claudecode.StateFailed)
			reply.CauseType = claudeCodeCause(err)
		}
		log.Info("bridge: claude code signin observed", "command_id", command.CommandID,
			"state", reply.State, "resolved_from", reply.ResolvedFrom,
			"claude_path", reply.ClaudePath, "cause_type", string(reply.CauseType))
		kind, payload := Outbound(KindReply, SchemaClaudeCodeSignIn, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
