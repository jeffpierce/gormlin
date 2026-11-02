package bridge

import (
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const computerUseCommandIDMaxBytes = 128

func init() {
	schemaTable[KindQuery][seam.SchemaComputerUse] = struct{}{}
	schemaTable[KindCommand][seam.SchemaComputerUse] = struct{}{}
	schemaTable[KindReply][seam.SchemaComputerUse] = struct{}{}
}

func (r *Router) routeComputerUse(env Envelope, deps Deps, log *slog.Logger) {
	var request seam.ComputerUseRequest
	if !decodeDiscovery(env.Payload, &request) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Computer use requires a status query or Stop command with no additional fields.", seam.RefusalMalformedRequest, log)
		return
	}
	if env.Kind == KindQuery && request.Action == seam.ComputerUseActionStatus && request.CommandID == nil {
		if deps.ComputerUse == nil {
			r.replyErrorCause(env, seam.CodeRouteUnavailable, "Computer-use status is unavailable on this host.", seam.RefusalCapabilityNotWired, log)
			return
		}
		state := deps.ComputerUse.Status()
		log.Info("bridge: computer-use status observed", "status", state.Status, "mode", state.Mode,
			"generation", state.Generation, "action_count", state.ActionCount)
		r.postComputerUseState(env, state, log)
		return
	}
	if env.Kind == KindCommand && request.Action == seam.ComputerUseActionStop {
		if request.CommandID == nil || !boundedComputerUseCommandID(*request.CommandID) {
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Computer-use Stop requires a bounded command_id.", seam.RefusalMissingCoordinates, log)
			return
		}
		if deps.ComputerUse == nil {
			r.replyErrorCause(env, seam.CodeRouteUnavailable, "Computer-use Stop is unavailable on this host.", seam.RefusalCapabilityNotWired, log)
			return
		}
		log.Info("bridge: computer-use Stop accepted", "command_id", *request.CommandID)
		deps.ComputerUse.RequestStop("operator_stop")
		state := deps.ComputerUse.Status()
		log.Info("bridge: computer-use Stop observed", "command_id", *request.CommandID, "status", state.Status,
			"mode", state.Mode, "generation", state.Generation)
		r.postComputerUseState(env, state, log)
		return
	}
	if env.Kind != KindQuery && env.Kind != KindCommand {
		r.replyErrorCause(env, seam.CodeBridgeUnknownSchema, "Computer use accepts only status queries and Stop commands.", seam.RefusalUnknownSchema, log)
		return
	}
	r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Computer use accepts action=status on queries and action=stop on commands.", seam.RefusalUnknownAction, log)
}

func boundedComputerUseCommandID(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= computerUseCommandIDMaxBytes
}

func (r *Router) postComputerUseState(env Envelope, state computeruse.State, log *slog.Logger) {
	kind, payload := OutboundWire(KindReply, seam.SchemaComputerUse, env.CorrelationID,
		seam.ComputerUseStatusReply{SchemaVersion: seam.SchemaComputerUse, State: wireComputerUseState(state)})
	log.Info("bridge: computer-use reply", "schema", seam.SchemaComputerUse, "status", state.Status,
		"generation", state.Generation)
	r.post(kind, payload, env.CorrelationID)
}

// wireComputerUseState is the page's view of a session observation. The
// owner's human-input callback never leaves the host.
func wireComputerUseState(s computeruse.State) seam.ComputerUseState {
	out := seam.ComputerUseState{
		SchemaVersion: s.SchemaVersion, Supported: s.Supported, SessionID: s.SessionID, Generation: s.Generation,
		Status: seam.ComputerUseStatus(s.Status), Mode: seam.ComputerUseMode(s.Mode),
		Owner: seam.ComputerUseOwner{OperationID: s.Owner.OperationID, ConversationID: s.Owner.ConversationID, AgentID: s.Owner.AgentID,
			TraceID: s.Owner.TraceID, ConfigRevision: s.Owner.ConfigRevision, HumanInputID: s.Owner.HumanInputID},
		Target: s.Target, WindowID: s.WindowID, Action: s.Action, ElementID: s.ElementID, ToolCallID: s.ToolCallID, Reason: s.Reason,
		ActionCount: s.ActionCount, CanStop: s.CanStop, UpdatedAt: s.UpdatedAt.Format(time.RFC3339Nano),
	}
	if !s.StartedAt.IsZero() {
		out.StartedAt = s.StartedAt.Format(time.RFC3339Nano)
	}
	return out
}
