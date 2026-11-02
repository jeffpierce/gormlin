package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.SchemaDiscordAdminRead] = struct{}{}
	schemaTable[KindReply][seam.SchemaDiscordAdminRead] = struct{}{}
	schemaTable[KindCommand][seam.SchemaDiscordAdminApply] = struct{}{}
	schemaTable[KindReply][seam.SchemaDiscordAdminApply] = struct{}{}
	schemaTable[KindQuery][seam.SchemaDiscordDeliveryHistory] = struct{}{}
	schemaTable[KindReply][seam.SchemaDiscordDeliveryHistory] = struct{}{}
	schemaTable[KindCommand][seam.SchemaDiscordDeliveryReroute] = struct{}{}
	schemaTable[KindReply][seam.SchemaDiscordDeliveryReroute] = struct{}{}
}

func (r *Router) routeDiscordDelivery(env Envelope, deps Deps, log *slog.Logger) {
	if deps.DiscordDelivery == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Discord delivery history is unavailable.", log)
		return
	}
	var query *seam.DiscordDeliveryHistoryQuery
	var command *seam.DiscordDeliveryReroute
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	switch env.SchemaVersion {
	case seam.SchemaDiscordDeliveryHistory:
		if env.Kind != KindQuery {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord delivery history requires a query.", log)
			return
		}
		query = &seam.DiscordDeliveryHistoryQuery{}
		if decoder.Decode(query) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord delivery history query is invalid.", log)
			return
		}
	case seam.SchemaDiscordDeliveryReroute:
		if env.Kind != KindCommand {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord delivery rerouting requires an operator command.", log)
			return
		}
		command = &seam.DiscordDeliveryReroute{}
		if decoder.Decode(command) != nil || decoder.Decode(&struct{}{}) != io.EOF || command.CommandID == "" || command.DeliveryID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord delivery reroute command is invalid.", log)
			return
		}
	default:
		r.replyError(env, seam.CodeProtocolUnqualified, "Discord delivery request schema is unsupported.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if command != nil {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		var value any
		var err error
		if query != nil {
			value, err = deps.DiscordDelivery.ReadDiscordDeliveryHistory(ctx, *deps.Endpoint, *query)
		} else {
			value, err = deps.DiscordDelivery.RerouteDiscordDelivery(ctx, *deps.Endpoint, *command)
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Discord delivery request could not be completed.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, value)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routeDiscordAdmin(env Envelope, deps Deps, log *slog.Logger) {
	if deps.DiscordAdmin == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Discord integration controls are unavailable.", log)
		return
	}
	var command *seam.DiscordAdminApply
	if env.SchemaVersion == seam.SchemaDiscordAdminApply {
		command = &seam.DiscordAdminApply{}
		decoder := json.NewDecoder(bytes.NewReader(env.Payload))
		decoder.DisallowUnknownFields()
		if decoder.Decode(command) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord settings require a valid apply command.", log)
			return
		}
		if env.Kind != KindCommand {
			r.replyError(env, seam.CodeProtocolUnqualified, "Discord settings changes require a command.", log)
			return
		}
	} else if env.Kind != KindQuery {
		r.replyError(env, seam.CodeProtocolUnqualified, "Discord settings read requires a query.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if command != nil {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		var value any
		var err error
		if command == nil {
			value, err = deps.DiscordAdmin.ReadDiscordAdmin(ctx, *deps.Endpoint)
		} else {
			value, err = deps.DiscordAdmin.ApplyDiscordAdmin(ctx, *deps.Endpoint, *command)
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Discord settings could not be applied or read.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, value)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
