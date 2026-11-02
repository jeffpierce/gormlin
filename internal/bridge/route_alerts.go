package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.SchemaAlertsRead] = struct{}{}
	schemaTable[KindCommand][seam.SchemaAlertsApply] = struct{}{}
	schemaTable[KindReply][seam.SchemaAlertsRead] = struct{}{}
	schemaTable[KindReply][seam.SchemaAlertsApply] = struct{}{}
}

func (r *Router) routeAlerts(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Alerts == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Alerts and ceilings are unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var body any
		var err error
		switch env.SchemaVersion {
		case seam.SchemaAlertsRead:
			body, err = deps.Alerts.Read(ctx)
		case seam.SchemaAlertsApply:
			var command seam.AlertPreferenceCommand
			if err = json.Unmarshal(env.Payload, &command); err == nil {
				command.Source = "admin"
				body, err = deps.Alerts.Apply(ctx, command)
			}
		default:
			err = seam.TypedError{Code: seam.CodeConfigInvalid, Message: "Unknown alerts request."}
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
