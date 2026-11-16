package bridge

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Routing for source models: a command-lane request with
// read-like effect and no persistence. The principal is stamped here, never
// accepted from the page, and the request never carries a credential.
//
// The page may name ONE source, in one of the contract's two forms: the
// coordinates of one gormlin.credential-discovery.v1 row, or one enrolled
// account_id. Nothing else is admitted, and a request that mixes the two forms
// or names neither is refused before it reaches the host.

func init() {
	schemaTable[KindCommand][seam.SourceModelsSchema] = struct{}{}
	schemaTable[KindReply][seam.SourceModelsSchema] = struct{}{}
}

func (r *Router) routeSourceModels(env Envelope, deps Deps, log *slog.Logger) {
	if deps.SourceModels == nil || !discoveryEndpointReady(deps) {
		r.replyError(env, seam.CodeRouteUnavailable, "Source model listing is unavailable for this host endpoint.", log)
		return
	}
	if env.Kind != KindCommand {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Source model listing accepts a command message.", log)
		return
	}
	var request seam.SourceModelsRequest
	// ValidForm is the seam's own single discriminator (internal/seam/source_models.go),
	// so the bridge and the host cannot disagree about which form arrived.
	if !decodeDiscovery(env.Payload, &request) || !request.ValidForm() {
		r.replyError(env, seam.CodeProtocolUnqualified,
			"Source model listing requires command_id and either one discovered source or one enrolled account.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneCommand, env, func(ctx context.Context) {
		reply, err := deps.SourceModels.List(ctx, request)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		startWindows := addStartWindows(ctx, deps, request, &reply)
		tooSmall, unknown := startWindowCounts(reply.StartWindows)
		if startWindows != "answered" && startWindows != "not_asked" && startWindows != "no_inventory" {
			log.Info("source models start windows not answered", "module", "bridge", "operation_id", string(request.CommandID),
				"decision_point", "first_run_start_window", "account_id", reply.AccountID, "route_instance_id", reply.RouteInstanceID,
				"cause", startWindows, "effect", "the model list is shown without window marks")
		}
		kind, payload := OutboundWire(KindReply, seam.SourceModelsSchema, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
		log.Debug("source models bridge reply", "module", "bridge",
			"operation_id", string(request.CommandID), "decision", "reply_posted",
			"source_id", reply.SourceID, "account_id", reply.AccountID, "route_type_id", reply.RouteTypeID,
			"inventory_observed", reply.InventoryObserved, "cause_type", string(reply.CauseType),
			"models", len(reply.Models), "served_from", reply.ServedFrom, "age", reply.Age,
			"start_windows", startWindows, "start_windows_too_small", tooSmall, "start_windows_unknown", unknown)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
