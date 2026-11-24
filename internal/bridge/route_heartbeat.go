package bridge

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][seam.HeartbeatControlSchema] = struct{}{}
	}
}

func (r *Router) routeHeartbeat(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Heartbeats == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Heartbeat controls are unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejected := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		body, err := heartbeatRequest(ctx, env, deps)
		if err != nil {
			logRefusalContext(log, "heartbeat control refused", err, seam.CodeRouteUnavailable, "module", "heartbeat", "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		if reply, ok := body.(*seam.HeartbeatControlReply); ok && env.Kind == KindCommand && reply.Schedule != nil {
			saved := *reply.Schedule
			provenance := "none"
			if saved.RouteModel != nil {
				provenance = "route_model"
			} else if saved.Binding != (seam.WorkBindingIntent{}) {
				provenance = "legacy_binding"
			}
			log.Info("heartbeat schedule saved", "module", "heartbeat", "receipt", true,
				"correlation_id", env.CorrelationID, "action", reply.Action, "command_id", reply.CommandID,
				"schedule_id", saved.ScheduleID, "schedule_revision", saved.Revision,
				"standing_agent_id", saved.StandingAgentID, "conversation_id", saved.Destination.ConversationID,
				"config_revision", saved.ExpectedConfigRevision, "enabled", saved.Enabled,
				"interval_seconds", saved.IntervalSeconds, "cron", saved.Cron, "next_due_at", saved.NextDueAt, "saved_provider_provenance", provenance)
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejected, log)
	}
}

func heartbeatRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	request, err := decodeHeartbeatRequest(env)
	if err != nil {
		return nil, err
	}
	body := &seam.HeartbeatControlReply{SchemaVersion: seam.HeartbeatControlSchema, Action: request.Action}
	endpoint := *deps.Endpoint
	if env.Kind == KindQuery {
		switch request.Action {
		case seam.HeartbeatActionPrepare:
			var prepared seam.HeartbeatPrepared
			prepared, err = deps.Heartbeats.Prepare(ctx, endpoint, request.AgentID)
			body.Prepared = &prepared
		case seam.HeartbeatActionPrepareExisting:
			var prepared seam.HeartbeatPrepared
			prepared, err = deps.Heartbeats.PrepareExisting(ctx, endpoint, request.ScheduleID)
			body.Prepared = &prepared
		case seam.HeartbeatActionList:
			var page seam.HeartbeatSchedulePage
			page, err = deps.Heartbeats.List(ctx, endpoint, request.Cursor, request.Limit)
			body.SchedulePage = &page
		case seam.HeartbeatActionOccurrences:
			var page seam.HeartbeatOccurrencePage
			page, err = deps.Heartbeats.Occurrences(ctx, endpoint, request.ScheduleID, request.Cursor, request.Limit)
			body.OccurrencePage = &page
		default:
			return nil, errors.New("Unknown heartbeat query.")
		}
		return body, err
	}
	if request.Action == seam.HeartbeatActionPauseAll || request.Action == seam.HeartbeatActionResumeAll {
		var result seam.HeartbeatBulkResult
		if request.Action == seam.HeartbeatActionPauseAll {
			result, err = deps.Heartbeats.PauseAll(ctx, endpoint)
		} else {
			result, err = deps.Heartbeats.ResumeAll(ctx, endpoint)
		}
		body.Result = &result
		return body, err
	}
	if request.Action == seam.HeartbeatActionDelete && request.Delete != nil && request.Create == nil && request.Update == nil && request.Release == nil {
		err = deps.Heartbeats.Delete(ctx, endpoint, *request.Delete)
		body.CommandID, body.ScheduleID = request.Delete.CommandID, request.Delete.ScheduleID
		return body, err
	}
	var schedule seam.HeartbeatSchedule
	if request.Action == seam.HeartbeatActionRelease && request.Release != nil && request.Create == nil && request.Update == nil {
		var occurrence seam.HeartbeatOccurrence
		occurrence, err = deps.Heartbeats.Release(ctx, endpoint, *request.Release)
		body.Occurrence, body.CommandID = &occurrence, request.Release.CommandID
		return body, err
	}
	switch {
	case request.Action == seam.HeartbeatActionCreate && request.Create != nil && request.Update == nil:
		schedule, err = deps.Heartbeats.Create(ctx, endpoint, *request.Create)
		body.CommandID = request.Create.CommandID
	case request.Action == seam.HeartbeatActionUpdate && request.Update != nil && request.Create == nil:
		schedule, err = deps.Heartbeats.Update(ctx, endpoint, *request.Update)
		body.CommandID = request.Update.CommandID
	default:
		return nil, errors.New("Unknown or incomplete heartbeat command.")
	}
	body.Schedule = &schedule
	return body, err
}

// An already-open Admin page may still echo a schedule revision after the
// host restarts. Accept just that old field and keep the strict decoder for
// the rest of the request.
func decodeHeartbeatRequest(env Envelope) (seam.HeartbeatControlRequest, error) {
	var wire struct {
		seam.HeartbeatControlRequest
		Update *struct {
			seam.HeartbeatScheduleUpdate
			LegacyRevision int64 `json:"expected_revision"`
		} `json:"update,omitempty"`
		Delete *struct {
			seam.HeartbeatScheduleDelete
			LegacyRevision int64 `json:"expected_revision"`
		} `json:"delete,omitempty"`
	}
	if err := continuityDecode(env, &wire); err != nil {
		return seam.HeartbeatControlRequest{}, err
	}
	request := wire.HeartbeatControlRequest
	if wire.Update != nil {
		request.Update = &wire.Update.HeartbeatScheduleUpdate
	}
	if wire.Delete != nil {
		request.Delete = &wire.Delete.HeartbeatScheduleDelete
	}
	return request, nil
}
