package bridge

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Retiring archives a standing agent's entries and takes it off the roster;
// restoring brings it back (project lead, 2026-11-02: "Approved"). From the window
// these are always the operator's.
const (
	SchemaAgentRetire  = seam.SchemaAgentRetire
	SchemaAgentRestore = seam.SchemaAgentRestore
	SchemaAgentRetired = seam.SchemaAgentRetired
)

func init() {
	schemaTable[KindCommand][SchemaAgentRetire] = struct{}{}
	schemaTable[KindCommand][SchemaAgentRestore] = struct{}{}
	schemaTable[KindQuery][SchemaAgentRetired] = struct{}{}
	for _, schema := range []string{SchemaAgentRetire, SchemaAgentRestore, SchemaAgentRetired} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeAgentLifecycle(env Envelope, deps Deps, log *slog.Logger) {
	valid := (env.Kind == KindCommand && (env.SchemaVersion == SchemaAgentRetire || env.SchemaVersion == SchemaAgentRestore)) ||
		(env.Kind == KindQuery && env.SchemaVersion == SchemaAgentRetired)
	if !valid {
		r.replyError(env, seam.CodeProtocolUnqualified, "Agent lifecycle mutations require commands; retired listings require queries.", log)
		return
	}
	if deps.AgentLifecycle == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Retiring and restoring agents is unavailable on this host.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejected := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		var body any
		var err error
		if env.SchemaVersion == SchemaAgentRetired {
			var list []seam.RetiredStandingAgent
			if err = continuityDecode(env, &struct{}{}); err == nil {
				list, err = deps.AgentLifecycle.ListRetiredStandingAgents(ctx)
				body = seam.RetiredAgentsReply{RetiredAgents: list}
			}
		} else {
			var req seam.AgentLifecycleRequest
			if err = continuityDecode(env, &req); err == nil && req.StandingAgentID == "" {
				err = seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "Retire and restore name one standing_agent_id."}
			}
			if err == nil {
				log.Info("agent lifecycle request", "module", "bridge", "schema", env.SchemaVersion, "standing_agent_id", req.StandingAgentID)
				if env.SchemaVersion == SchemaAgentRetire {
					body, err = deps.AgentLifecycle.RetireStandingAgent(ctx, req.StandingAgentID)
				} else {
					body, err = deps.AgentLifecycle.RestoreStandingAgent(ctx, req.StandingAgentID)
				}
			}
		}
		if err != nil {
			message := "agent lifecycle failed"
			var typed seam.TypedError
			if errors.As(err, &typed) {
				if typed.Phase == seam.PhaseValidation {
					message = "agent lifecycle refused"
				}
				if typed.Phase == seam.PhaseCommit || typed.Phase == seam.PhaseReconciliation {
					message = "agent lifecycle reconciliation required"
				}
			}
			logRefusalContext(log, message, err, seam.CodeRouteUnavailable, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejected, log)
	}
}
