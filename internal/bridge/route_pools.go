package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaRoutePools = routing.SchemaPools

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaRoutePools] = struct{}{}
	}
}

// RoutePoolAdmin is the pool list Admin reads and edits, Auto for the Chat
// model menu, and a choice's members for the Chat context meter (routing.Pools).
type RoutePoolAdmin interface {
	List(context.Context) ([]routing.Pool, error)
	Save(context.Context, routing.Pool) (routing.Pool, error)
	Delete(context.Context, string) error
	Auto(context.Context, seam.RouteModelIntent) (routing.AutoView, error)
	Members(context.Context, seam.RouteModelIntent) (routing.Pool, []routing.MemberRoute, error)
}

// routeRoutePools serves Admin and the Chat menu: "list" and "auto" queries,
// and "save" or "delete" commands. A validation failure replies with its exact
// cause; nothing is saved.
func (r *Router) routeRoutePools(env Envelope, deps Deps, log *slog.Logger) {
	if deps.RoutePools == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Route pools are unavailable.", log)
		return
	}
	var request routing.PoolsRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Route pools require a list, auto, save or delete action.", log)
		return
	}
	write := request.Action == routing.PoolsSave || request.Action == routing.PoolsDelete
	read := request.Action == routing.PoolsList || request.Action == routing.PoolsAuto
	if !read && !write || env.Kind == KindQuery && write || env.Kind == KindCommand && !write {
		r.replyError(env, seam.CodeProtocolUnqualified, "The route-pool action does not match its request kind.", log)
		return
	}
	if request.Action == routing.PoolsAuto && request.RouteModel == nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Auto needs the route_model of an Auto choice.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if write {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		var err error
		reply := routing.PoolsReply{SchemaVersion: SchemaRoutePools, CommandID: request.CommandID, Pools: []routing.Pool{}}
		switch request.Action {
		case routing.PoolsAuto:
			var auto routing.AutoView
			auto, err = deps.RoutePools.Auto(ctx, *request.RouteModel)
			reply.Auto = &auto
		case routing.PoolsSave:
			var pool routing.Pool
			if request.Pool != nil {
				pool = *request.Pool
			}
			_, err = deps.RoutePools.Save(ctx, pool)
		case routing.PoolsDelete:
			err = deps.RoutePools.Delete(ctx, request.PoolID)
		}
		if err == nil && request.Action != routing.PoolsAuto {
			reply.Pools, err = deps.RoutePools.List(ctx)
		}
		if err != nil {
			log.Warn("routing: pool request failed", "module", "routing", "action", string(request.Action), "pool_id", request.PoolID, "error", err.Error())
			r.replyError(env, seam.CodeConfigInvalid, err.Error(), log)
			return
		}
		if reply.Pools == nil {
			reply.Pools = []routing.Pool{}
		}
		kind, payload := OutboundWire(KindReply, SchemaRoutePools, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
