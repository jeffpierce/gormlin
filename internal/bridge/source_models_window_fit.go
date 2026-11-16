package bridge

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// startWindowsDeadline bounds the start-window answer added to a listing. A
// slower answer leaves its models unknown, which never marks one too small.
const startWindowsDeadline = 10 * time.Second

// addStartWindows answers a request's StartWindows on an observed listing:
// each choosable listed model becomes the exact route model first run would
// save (the listed route, its payer and its first execution mode, as the
// model step defaults to) and the message authority says whether the
// conversation "Open Gormlin" opens fits it. It returns what it decided, for
// the reply's debug line.
func addStartWindows(ctx context.Context, deps Deps, request seam.SourceModelsRequest, reply *seam.SourceModelsReply) string {
	if !request.StartWindows {
		return "not_asked"
	}
	if !reply.InventoryObserved || len(reply.Models) == 0 {
		return "no_inventory"
	}
	reader, ok := deps.Authority.(seam.SourceModelStartWindowReader)
	if !ok {
		return "reader_unavailable"
	}
	routes, decision := startWindowRoutes(ctx, deps, *reply)
	if decision != "" {
		return decision
	}
	bounded, cancel := context.WithTimeout(ctx, startWindowsDeadline)
	defer cancel()
	reply.StartWindows = reader.StartWindows(bounded, routes)
	return "answered"
}

// startWindowRoutes builds one exact route model per choosable listed model,
// or names why none can be built.
func startWindowRoutes(ctx context.Context, deps Deps, reply seam.SourceModelsReply) ([]seam.RouteModelIntent, string) {
	if deps.ProviderAdmin == nil {
		return nil, "topology_unavailable"
	}
	topology, err := deps.ProviderAdmin.ReadProviderTopology(ctx)
	if err != nil {
		return nil, "topology_unavailable"
	}
	var route *seam.ProviderTopologyRoute
	for i := range topology.Routes {
		if topology.Routes[i].ID == reply.RouteInstanceID && topology.Routes[i].AccountID == reply.AccountID {
			route = &topology.Routes[i]
			break
		}
	}
	if route == nil || route.BillingLaneID == "" || len(route.Modes) == 0 {
		return nil, "route_unobserved"
	}
	routes := make([]seam.RouteModelIntent, 0, len(reply.Models))
	for _, model := range reply.Models {
		if model.UnavailableReason != "" {
			continue
		}
		routes = append(routes, seam.RouteModelIntent{AccountID: seam.OpaqueID(reply.AccountID),
			RouteInstanceID: seam.OpaqueID(reply.RouteInstanceID), RouteTypeID: seam.OpaqueID(reply.RouteTypeID),
			RouteGeneration: reply.RouteGeneration, CredentialReference: seam.CredentialReferenceID(reply.CredentialReferenceID),
			CredentialGeneration: reply.CredentialGeneration, ConfigurationRevision: reply.ConfigRevision,
			BillingLaneID: seam.OpaqueID(route.BillingLaneID), VendorModelID: model.ID, ExecutionMode: route.Modes[0],
			ObservationID: reply.ObservationID})
	}
	if len(routes) == 0 {
		return nil, "no_choosable_model"
	}
	return routes, ""
}

// startWindowCounts is how many answered rows were too small and unknown.
func startWindowCounts(rows []seam.SourceModelStartWindow) (tooSmall, unknown int) {
	for _, row := range rows {
		switch {
		case row.ForcesCompaction:
			tooSmall++
		case row.Unknown != "":
			unknown++
		}
	}
	return tooSmall, unknown
}
