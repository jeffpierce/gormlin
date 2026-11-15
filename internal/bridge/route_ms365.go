package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaMS365Status = seam.SchemaMS365Status
	SchemaMS365Action = seam.SchemaMS365Action
)

func init() {
	schemaTable[KindQuery][SchemaMS365Status] = struct{}{}
	schemaTable[KindCommand][SchemaMS365Action] = struct{}{}
	schemaTable[KindReply][SchemaMS365Status] = struct{}{}
	schemaTable[KindReply][SchemaMS365Action] = struct{}{}
}

func (r *Router) routeForMS365(schema string) routeHandler {
	switch schema {
	case SchemaMS365Status, SchemaMS365Action:
		return r.routeMS365
	}
	return nil
}

// routeMS365 retains long-running work under lane lifetime ownership without
// occupying a FIFO drainer. Status also waits on the manager's operation lock,
// so it must not block unrelated diagnostics while configure installs.
func (r *Router) routeMS365(env Envelope, deps Deps, log *slog.Logger) {
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand && env.SchemaVersion == SchemaMS365Action {
		lane = seam.LaneCommand
	} else if env.Kind != KindQuery || env.SchemaVersion != SchemaMS365Status {
		r.replyError(env, seam.CodeProtocolUnqualified, "Microsoft 365 actions require commands; status requires a query.", log)
		return
	}
	if deps.MS365 == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "The Teams MCP preset is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
		defer cancel()
		var (
			status seam.MS365Status
			err    error
		)
		if env.SchemaVersion == SchemaMS365Status {
			var request struct{}
			if err = decodeMCPBridge(env.Payload, &request); err == nil {
				status, err = deps.MS365.Status(ctx)
			}
		} else {
			var request seam.MS365ActionRequest
			if err = decodeMCPBridge(env.Payload, &request); err == nil {
				status, err = deps.MS365.Do(ctx, request)
			}
		}
		if err != nil {
			log.Warn("Teams MCP preset request failed", "module", string(seam.ModuleMS365MCP),
				"schema", env.SchemaVersion, "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, status)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
