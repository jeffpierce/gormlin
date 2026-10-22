package bridge

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Routing for contracts/catalog/source-models.v1.md: a command-lane request with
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
	request.PrincipalID = deps.Endpoint.PrincipalID
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		reply, err := deps.SourceModels.List(ctx, request)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, seam.SourceModelsSchema, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
		log.Debug("source models bridge reply", "module", "bridge",
			"operation_id", string(request.CommandID), "decision", "reply_posted",
			"source_id", reply.SourceID, "account_id", reply.AccountID, "route_type_id", reply.RouteTypeID,
			"inventory_observed", reply.InventoryObserved, "cause_type", string(reply.CauseType),
			"models", len(reply.Models), "served_from", reply.ServedFrom, "age", reply.Age)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
