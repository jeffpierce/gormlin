package bridge

import (
	"context"
	"errors"
	"log/slog"
	"time"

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
	ok, rejected := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := heartbeatRequest(ctx, env, deps)
		if err != nil {
			logRefusalContext(log, "heartbeat control refused", err, seam.CodeRouteUnavailable, "module", "heartbeat", "correlation_id", env.CorrelationID, "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		if reply, ok := body.(map[string]any); ok && env.Kind == KindCommand {
			if saved, ok := reply["schedule"].(seam.HeartbeatSchedule); ok {
				provenance := "none"
				if saved.RouteModel != nil {
					provenance = "route_model"
				} else if saved.Binding != (seam.WorkBindingIntent{}) {
					provenance = "legacy_binding"
				}
				log.Info("heartbeat schedule saved", "module", "heartbeat", "receipt", true,
					"correlation_id", env.CorrelationID, "action", reply["action"], "command_id", reply["command_id"],
					"schedule_id", saved.ScheduleID, "schedule_revision", saved.Revision,
					"standing_agent_id", saved.StandingAgentID, "conversation_id", saved.Destination.ConversationID,
					"config_revision", saved.ExpectedConfigRevision, "enabled", saved.Enabled,
					"interval_seconds", saved.IntervalSeconds, "cron", saved.Cron, "next_due_at", saved.NextDueAt, "saved_provider_provenance", provenance)
			}
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejected, log)
	}
}

func heartbeatRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	var request struct {
		Action     string                        `json:"action"`
		AgentID    seam.OpaqueID                 `json:"standing_agent_id,omitempty"`
		ScheduleID seam.OpaqueID                 `json:"schedule_id,omitempty"`
		Cursor     string                        `json:"cursor,omitempty"`
		Limit      int                           `json:"limit,omitempty"`
		Create     *seam.HeartbeatScheduleCreate `json:"create,omitempty"`
		Update     *seam.HeartbeatScheduleUpdate `json:"update,omitempty"`
		Delete     *seam.HeartbeatScheduleDelete `json:"delete,omitempty"`
		Release    *seam.HeartbeatReleaseCommand `json:"release,omitempty"`
	}
	if err := continuityDecode(env, &request); err != nil {
		return nil, err
	}
	body := map[string]any{"schema_version": seam.HeartbeatControlSchema, "action": request.Action}
	endpoint := *deps.Endpoint
	var err error
	if env.Kind == KindQuery {
		switch request.Action {
		case "prepare":
			body["prepared"], err = deps.Heartbeats.Prepare(ctx, endpoint, request.AgentID)
		case "prepare_existing":
			body["prepared"], err = deps.Heartbeats.PrepareExisting(ctx, endpoint, request.ScheduleID)
		case "list":
			body["page"], err = deps.Heartbeats.List(ctx, endpoint, request.Cursor, request.Limit)
		case "occurrences":
			body["page"], err = deps.Heartbeats.Occurrences(ctx, endpoint, request.ScheduleID, request.Cursor, request.Limit)
		default:
			return nil, errors.New("Unknown heartbeat query.")
		}
		return body, err
	}
	if request.Action == "pause_all" || request.Action == "resume_all" {
		var result seam.HeartbeatBulkResult
		if request.Action == "pause_all" {
			result, err = deps.Heartbeats.PauseAll(ctx, endpoint)
		} else {
			result, err = deps.Heartbeats.ResumeAll(ctx, endpoint)
		}
		body["result"] = result
		return body, err
	}
	if request.Action == "delete" && request.Delete != nil && request.Create == nil && request.Update == nil && request.Release == nil {
		err = deps.Heartbeats.Delete(ctx, endpoint, *request.Delete)
		body["command_id"], body["schedule_id"] = request.Delete.CommandID, request.Delete.ScheduleID
		return body, err
	}
	var schedule seam.HeartbeatSchedule
	if request.Action == "release" && request.Release != nil && request.Create == nil && request.Update == nil {
		var occurrence seam.HeartbeatOccurrence
		occurrence, err = deps.Heartbeats.Release(ctx, endpoint, *request.Release)
		body["occurrence"], body["command_id"] = occurrence, request.Release.CommandID
		return body, err
	}
	switch {
	case request.Action == "create" && request.Create != nil && request.Update == nil:
		schedule, err = deps.Heartbeats.Create(ctx, endpoint, *request.Create)
		body["command_id"] = request.Create.CommandID
	case request.Action == "update" && request.Update != nil && request.Create == nil:
		schedule, err = deps.Heartbeats.Update(ctx, endpoint, *request.Update)
		body["command_id"] = request.Update.CommandID
	default:
		return nil, errors.New("Unknown or incomplete heartbeat command.")
	}
	body["schedule"] = schedule
	return body, err
}
