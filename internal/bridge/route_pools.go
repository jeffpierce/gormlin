package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
// model menu, a choice's members for the Chat context meter, and the decision
// model's Download action (routing.Pools).
type RoutePoolAdmin interface {
	List(context.Context) ([]routing.Pool, error)
	Save(context.Context, routing.Pool) (routing.Pool, error)
	Delete(context.Context, string) error
	Auto(context.Context, seam.RouteModelIntent) (routing.AutoView, error)
	Members(context.Context, seam.RouteModelIntent) (routing.Pool, []routing.MemberRoute, error)
	DeciderStatus(context.Context) routing.DeciderStatus
	PullDecisionModel(context.Context) routing.DeciderStatus
	VendorOrder(context.Context) routing.VendorOrder
	SaveVendorOrder(context.Context, []string) error
}

// routeRoutePools serves Admin and the Chat menu: "list", "auto" and "decider" queries,
// and "save", "delete", "save_vendor_order" or "pull_decision_model" commands. A validation failure replies with its exact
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
		r.replyError(env, seam.CodeProtocolUnqualified, "Route pools require a list, auto, decider, save, delete, save_vendor_order or pull_decision_model action.", log)
		return
	}
	write := request.Action == routing.PoolsSave || request.Action == routing.PoolsDelete || request.Action == routing.PoolsPullDecisionModel ||
		request.Action == routing.PoolsSaveVendorOrder
	read := request.Action == routing.PoolsList || request.Action == routing.PoolsAuto || request.Action == routing.PoolsDecider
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
	accepted, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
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
		case routing.PoolsDecider:
			status := deps.RoutePools.DeciderStatus(ctx)
			reply.Decider = &status
		case routing.PoolsPullDecisionModel:
			status := deps.RoutePools.PullDecisionModel(ctx)
			reply.Decider = &status
		case routing.PoolsSaveVendorOrder:
			err = deps.RoutePools.SaveVendorOrder(ctx, request.VendorOrder)
		}
		if err == nil && request.Action != routing.PoolsAuto && request.Action != routing.PoolsDecider && request.Action != routing.PoolsPullDecisionModel {
			reply.Pools, err = deps.RoutePools.List(ctx)
		}
		if err == nil && (request.Action == routing.PoolsList || request.Action == routing.PoolsSaveVendorOrder) {
			var order routing.VendorOrder
			if reader, ok := deps.RoutePools.(interface {
				ReadVendorOrder(context.Context) (routing.VendorOrder, error)
			}); ok {
				order, err = reader.ReadVendorOrder(ctx)
			} else {
				order = deps.RoutePools.VendorOrder(ctx)
			}
			reply.VendorOrder = &order
		}
		if err != nil {
			log.Warn("routing: pool request failed", "module", "routing", "action", string(request.Action), "pool_id", request.PoolID,
				"command_id", request.CommandID, "code", typedCode(err, seam.CodeConfigInvalid), "error", err.Error())
			// A pool that no longer exists keeps its not-found code and plain sentence.
			message := err.Error()
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.Message != "" {
				message = typed.Message
			}
			r.replyTypedError(env, err, seam.CodeConfigInvalid, message, log)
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
