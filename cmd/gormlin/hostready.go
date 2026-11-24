package main

// hostready.go — the gormlin.host.ready.v1 payload builder and the
// classifier stand-in, split out of window.go to keep
// that file under the 300-line house limit. Same package, no new seams.

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/hostwire"
	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The ready payload types live in internal/bridge (wire_host_events.go), where
// tools/wiregen generates the page types from them.
type (
	hostReadyBinding    = hostwire.HostReadyBinding
	hostReadyStanding   = hostwire.HostReadyStanding
	hostReadyWorkCounts = hostwire.HostReadyWorkCounts
	hostReadyTool       = hostwire.HostReadyTool
	hostReady           = hostwire.HostReady
)

// buildHostReady maps d.cfg.Bindings and d.standing onto gormlin.host.ready.v1.
// Field-by-field mapping: catalog.ModelBinding.Coordinate carries
// ModelBindingID/AccountID/RouteTypeID/VendorModelID/ExecutionMode
// (contracts/catalog/embed.go:65-84, internal/seam/identity.go:91-99);
// VendorModelID is empty exactly when ModelSelectionHold is set
// (embed.go:73-75, embed.go:216-223), which this function reports as a null
// pointer rather than an empty string so the page can tell "no model" from
// "empty string model". Normalized provider bindings and routes use their
// configured labels from the same desired snapshot; legacy catalog bindings
// retain SelectionOrder (embed.go:70) as their exact display fallback. Standing fields come from
// seam.Conversation (internal/seam/ports.go:225-231), set by
// conversation.Store.EnsureStandingMain (internal/conversation/store.go:84-93)
// and threaded into windowDeps by boot.go's own "standing main" stage.
func buildHostReady(d windowDeps, incarnation string, metadata map[seam.OpaqueID]seam.UsageBindingMetadata, definitions []tools.ToolDefinition, readers ...seam.GlobalWorkReader) (hostReady, error) {
	counts, err := globalWorkCounts(context.Background(), d, readers...)
	if err != nil {
		return hostReady{}, fmt.Errorf("host.ready global work counts: %w", err)
	}
	bindings := make([]hostReadyBinding, 0, len(d.cfg.Bindings))
	for _, binding := range d.cfg.Bindings {
		coord := binding.Coordinate
		attribution, ok := metadata[coord.ModelBindingID]
		if !ok || attribution.BillingLaneID == "" {
			return hostReady{}, fmt.Errorf("host.ready binding %s has no configured billing lane metadata", coord.ModelBindingID)
		}
		var vendorModelID *string
		if !binding.ModelSelectionHold && coord.VendorModelID != "" {
			id := coord.VendorModelID
			vendorModelID = &id
		}
		bindingLabel, routeLabel := normalizedBindingLabels(d, string(coord.ModelBindingID), string(coord.RouteInstanceID))
		if d.cfg.Providers == nil {
			bindingLabel = string(binding.SelectionOrder)
		}
		bindings = append(bindings, hostReadyBinding{
			ModelBindingID: string(coord.ModelBindingID), AccountID: string(coord.AccountID),
			AccountLabel: attribution.AccountLabel, RouteInstanceID: string(coord.RouteInstanceID),
			RouteTypeID: string(coord.RouteTypeID), BillingLaneID: attribution.BillingLaneID,
			BillingLaneLabel: billingLaneLabel(d, attribution.BillingLaneID), VendorModelID: vendorModelID,
			RouteLabel: routeLabel, ExecutionMode: coord.ExecutionMode, Label: bindingLabel,
		})
	}
	return hostReady{
		// Every ready names this process run, so a request the page held across a restart can be told apart
		// from one for this host (the remote viewer and the desktop page alike).
		HostIncarnation: incarnation,
		Schema:          "gormlin.host.ready.v1",
		ConfigRevision:  d.rev.Revision,
		WorkspaceRoot:   d.workspaceRoot, WorkspaceSource: d.workspaceSource,
		Bindings: bindings,
		Standing: hostReadyStanding{
			StandingAgentID: string(d.standing.StandingAgentID),
			ConversationID:  string(d.standing.ConversationID),
			HeadID:          string(d.standing.HeadID),
			Generation:      d.standing.Generation,
		},
		GlobalWorkCounts: &counts,
		RegisteredTools:  registeredToolMetadata(definitions),
	}, nil
}

func registeredToolMetadata(definitions []tools.ToolDefinition) []hostReadyTool {
	out := make([]hostReadyTool, 0, len(definitions))
	for _, definition := range definitions {
		out = append(out, hostReadyTool{Name: definition.Name, Description: definition.Description})
	}
	return out
}

func globalWorkCounts(ctx context.Context, d windowDeps, readers ...seam.GlobalWorkReader) (hostReadyWorkCounts, error) {
	if d.store == nil && len(readers) == 0 {
		return hostReadyWorkCounts{}, fmt.Errorf("host.ready global work counts: configured conversation store is unavailable")
	}
	var reader seam.GlobalWorkReader = d.store
	if len(readers) > 0 && readers[0] != nil {
		reader = readers[0]
	}
	if reader == nil {
		return hostReadyWorkCounts{}, fmt.Errorf("host.ready global work counts: configured conversation store is unavailable")
	}
	counts, err := reader.GlobalWorkCounts(ctx)
	if err != nil {
		return hostReadyWorkCounts{}, err
	}
	return hostReadyWorkCounts{
		Running: counts.Running, Holds: counts.Holds, Unobserved: counts.Unobserved, Issues: counts.Issues,
	}, nil
}

func normalizedBindingLabels(d windowDeps, bindingID, routeID string) (string, string) {
	if d.cfg.Providers == nil {
		return "", ""
	}
	bindingLabel, routeLabel := "", ""
	for _, binding := range d.cfg.Providers.Desired.Bindings {
		if binding.ID == bindingID {
			bindingLabel = binding.Label
			break
		}
	}
	for _, route := range d.cfg.Providers.Desired.Routes {
		if route.ID == routeID {
			routeLabel = route.Label
			break
		}
	}
	return bindingLabel, routeLabel
}

func billingLaneLabel(d windowDeps, id string) string {
	if d.cfg.Providers == nil {
		return ""
	}
	for _, lane := range d.cfg.Providers.Desired.BillingLanes {
		if lane.ID == id {
			return lane.Label
		}
	}
	return ""
}

// hostClassifier delegates terminal classification to the shared outcome owner.
// Its continuation and recovery capabilities are composed in adjacent files.
type hostClassifier struct{}

func (hostClassifier) Classify(ctx context.Context, ev seam.ClassificationEvidence) seam.TypedError {
	return outcome.Classify(ctx, ev)
}
