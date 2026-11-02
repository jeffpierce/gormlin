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

const SchemaRoutePools = "gormlin.routing.pools.v1"

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaRoutePools] = struct{}{}
	}
}

// RoutePoolAdmin is the pool list Admin reads and edits (routing.Store).
type RoutePoolAdmin interface {
	List(context.Context) ([]routing.Pool, error)
	Save(context.Context, routing.Pool) (routing.Pool, error)
	Delete(context.Context, string) error
}

// routeRoutePools serves Admin: a "list" query, and "save" or "delete" commands.
// A validation failure replies with its exact cause; nothing is saved.
func (r *Router) routeRoutePools(env Envelope, deps Deps, log *slog.Logger) {
	if deps.RoutePools == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Route pools are unavailable.", log)
		return
	}
	var request struct {
		Action    string        `json:"action"`
		CommandID seam.OpaqueID `json:"command_id"`
		PoolID    string        `json:"pool_id"`
		Pool      routing.Pool  `json:"pool"`
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Route pools require a list, save or delete action.", log)
		return
	}
	write := request.Action == "save" || request.Action == "delete"
	if request.Action != "list" && !write || env.Kind == KindQuery && write || env.Kind == KindCommand && !write {
		r.replyError(env, seam.CodeProtocolUnqualified, "The route-pool action does not match its request kind.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if write {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		var err error
		switch request.Action {
		case "save":
			_, err = deps.RoutePools.Save(ctx, request.Pool)
		case "delete":
			err = deps.RoutePools.Delete(ctx, request.PoolID)
		}
		var pools []routing.Pool
		if err == nil {
			pools, err = deps.RoutePools.List(ctx)
		}
		if err != nil {
			log.Warn("routing: pool request failed", "module", "routing", "action", request.Action, "pool_id", request.PoolID, "error", err.Error())
			r.replyError(env, seam.CodeConfigInvalid, err.Error(), log)
			return
		}
		if pools == nil {
			pools = []routing.Pool{}
		}
		kind, payload := Outbound(KindReply, SchemaRoutePools, env.CorrelationID,
			map[string]any{"schema_version": SchemaRoutePools, "command_id": request.CommandID, "pools": pools})
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
