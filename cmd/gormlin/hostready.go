package main

// hostready.go — the gormlin.host.ready.v1 payload builder and the wave-2
// classifier stand-in, split out of window.go by the wave-2 join to keep
// that file under the 300-line house limit. Same package, no new seams.

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/outcome"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// hostReadyBinding is one gormlin.host.ready.v1 binding row.
type hostReadyBinding struct {
	ModelBindingID   string  `json:"model_binding_id"`
	AccountID        string  `json:"account_id"`
	AccountLabel     string  `json:"account_label"`
	RouteInstanceID  string  `json:"route_instance_id"`
	RouteTypeID      string  `json:"route_type_id"`
	BillingLaneID    string  `json:"billing_lane_id"`
	BillingLaneLabel string  `json:"billing_lane_label"`
	RouteLabel       string  `json:"route_label"`
	VendorModelID    *string `json:"vendor_model_id"`
	ExecutionMode    string  `json:"execution_mode"`
	Label            string  `json:"label"`
}

// hostReadyStanding is the gormlin.host.ready.v1 standing-conversation block.
type hostReadyStanding struct {
	StandingAgentID string `json:"standing_agent_id"`
	ConversationID  string `json:"conversation_id"`
	HeadID          string `json:"head_id"`
	Generation      int    `json:"generation"`
}

type hostReadyWorkCounts struct {
	Running    int  `json:"running"`
	Holds      int  `json:"holds"`
	Errors     *int `json:"errors,omitempty"`
	Unobserved int  `json:"unobserved"`
}

// hostReadyTool is the safe, operator-facing part of a registered tool
// definition. Input schemas are deliberately omitted: they are provider
// protocol data, not an Admin policy surface, and may contain implementation
// detail that is not useful to the operator.
type hostReadyTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// hostReady is the gormlin.host.ready.v1 payload posted to the page once the
// shell, the message authority, and the standing conversation are all live.
type hostReady struct {
	ImageImportAvailable bool                         `json:"image_import_available"`
	Endpoint             *seam.SurfaceEndpoint        `json:"endpoint,omitempty"`
	StandingRoute        *seam.StandingRoute          `json:"standing_route,omitempty"`
	Attachment           *seam.ConversationAttachment `json:"attachment,omitempty"`
	Schema               string                       `json:"schema"`
	ConfigRevision       uint64                       `json:"config_revision"`
	WorkspaceRoot        string                       `json:"workspace_root"`
	WorkspaceSource      string                       `json:"workspace_source"`
	Bindings             []hostReadyBinding           `json:"bindings"`
	Standing             hostReadyStanding            `json:"standing"`
	GlobalWorkCounts     *hostReadyWorkCounts         `json:"global_work_counts,omitempty"`
	RegisteredTools      []hostReadyTool              `json:"registered_tools"`
	// ToolFace is the Palace tool face's own state (palace-tool-face.v1.md's
	// named Admin consumer): enabled state, the address it ACTUALLY bound,
	// exposed families, hook state and the cause when a configured face is not
	// serving. Nil means no face was configured, which the Admin row shows as
	// unconfigured rather than as a failure.
	// This is the legacy single member: the FIRST face's state, kept until the
	// page reads ToolFaces.
	ToolFace *seam.FaceState `json:"tool_face,omitempty"`
	// ToolFaces is every Palace tool face's state in configured order: its id,
	// ACTIVE access table, bound address and cause. Nil means no face was composed.
	// It is the state at host-ready time; internal/toolface's FaceSet.States() is
	// the live read.
	ToolFaces []seam.FaceState `json:"tool_faces,omitempty"`
}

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
func buildHostReady(d windowDeps, metadata map[seam.OpaqueID]seam.UsageBindingMetadata, definitions []tools.ToolDefinition, readers ...seam.GlobalWorkReader) (hostReady, error) {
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
			RouteLabel: routeLabel, ExecutionMode: string(coord.ExecutionMode), Label: bindingLabel,
		})
	}
	return hostReady{
		Schema:         "gormlin.host.ready.v1",
		ConfigRevision: d.rev.Revision,
		WorkspaceRoot:  d.workspaceRoot, WorkspaceSource: d.workspaceSource,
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
		Running: counts.Running, Holds: counts.Holds, Unobserved: counts.Unobserved,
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
