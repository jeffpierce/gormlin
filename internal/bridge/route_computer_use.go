package bridge

import (
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const computerUseCommandIDMaxBytes = 128

type computerUseRequest struct {
	Action    string  `json:"action"`
	CommandID *string `json:"command_id,omitempty"`
}

type computerUseReply struct {
	SchemaVersion string            `json:"schema_version"`
	State         computeruse.State `json:"state"`
}

func init() {
	schemaTable[KindQuery][computeruse.Schema] = struct{}{}
	schemaTable[KindCommand][computeruse.Schema] = struct{}{}
	schemaTable[KindReply][computeruse.Schema] = struct{}{}
}

func (r *Router) routeComputerUse(env Envelope, deps Deps, log *slog.Logger) {
	var request computerUseRequest
	if !decodeDiscovery(env.Payload, &request) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "Computer use requires a status query or Stop command with no additional fields.", seam.RefusalMalformedRequest, log)
		return
	}
	if env.Kind == KindQuery && request.Action == "status" && request.CommandID == nil {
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
	if env.Kind == KindCommand && request.Action == "stop" {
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
	kind, payload := Outbound(KindReply, computeruse.Schema, env.CorrelationID,
		computerUseReply{SchemaVersion: computeruse.Schema, State: state})
	log.Info("bridge: computer-use reply", "schema", computeruse.Schema, "status", state.Status,
		"generation", state.Generation)
	r.post(kind, payload, env.CorrelationID)
}
