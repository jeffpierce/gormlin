package providerhost

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type AdminReader struct {
	config    *config.Authority
	resources *Resources
	log       *slog.Logger
}

// NewAdminReader returns the read-only provider topology observer. It retains
// only authority pointers; each call obtains immutable config and value-only
// runtime snapshots independently.
func NewAdminReader(authority *config.Authority, resources *Resources, logs ...*slog.Logger) seam.ProviderAdminReader {
	var log *slog.Logger
	if len(logs) > 0 {
		log = logs[0]
	}
	return &AdminReader{config: authority, resources: resources, log: log}
}

func (r *AdminReader) ReadProviderTopology(ctx context.Context) (seam.ProviderTopology, error) {
	if ctx == nil || ctx.Err() != nil || r == nil || r.config == nil {
		return seam.ProviderTopology{}, adminError(seam.CodeRouteUnavailable, "topology_dependencies_unavailable")
	}
	readOperationID := seam.NewOpaqueID()
	snapshot, readErr := r.config.Read(ctx)
	if readErr != nil {
		return seam.ProviderTopology{}, adminReadFailure(readErr, "configuration_unavailable")
	}
	if err := ctx.Err(); err != nil {
		return seam.ProviderTopology{}, adminReadFailure(ctx.Err(), "topology_context_cancelled")
	}
	if snapshot.Config.Providers == nil {
		out := emptyTopology()
		out.SchemaVersion, out.ConfigRevision = seam.ProviderTopologySchema, snapshot.Revision
		out.RuntimeState = seam.TopologyStateUnavailable
		out.Holds = append(out.Holds, seam.ProviderTopologyHold{TargetID: "providers", Cause: "provider_configuration_not_normalized"})
		return out, nil
	}
	state := snapshot.Config.Providers.DeepCopy()
	// Diagnostics retain raw desired intent. Structural validation is reported
	// separately and never rewrites a payer/account/reference to make it work.
	structural := state.Desired.ValidateStructure(providerconfig.DefaultRegistry())
	bindingTargets, metadata, localFailures := r.observeTopologyMetadata(ctx, state)

	diagnostics := providerruntime.Diagnostics{}
	runtimeAvailable := r.resources != nil && r.resources.Runtime != nil
	if runtimeAvailable {
		diagnostics = r.resources.Runtime.Diagnostics()
	}

	if err := ctx.Err(); err != nil {
		return seam.ProviderTopology{}, adminReadFailure(ctx.Err(), "topology_context_cancelled")
	}
	stateName := runtimeState(snapshot.Revision, diagnostics)
	if stateName == seam.TopologyStateRevisionMismatch && r.log != nil {
		r.log.Info("provider topology runtime revision differs", "module", "providerhost", "receipt", true,
			"operation_id", readOperationID, "cause", "topology_runtime_revision_mismatch",
			"configuration_revision", snapshot.Revision, "runtime_revision", diagnostics.ActiveRevision,
			"outcome", "reported")
	}
	if !runtimeAvailable {
		stateName = seam.TopologyStateUnavailable
	}
	// Read failures are value-only observations; Registry remains sole owner of
	// durable runtime availability. Prefer its existing exact route cause.
	for _, failure := range localFailures {
		if !hasRuntimeFailure(diagnostics, failure) {
			diagnostics.Unavailable = append(diagnostics.Unavailable, failure)
		}
	}
	causes := map[string]string{}
	for _, failure := range diagnostics.Unavailable {
		causes[string(failure.RouteInstanceID)] = failure.Cause
	}
	out := projectTopology(snapshot, state, bindingTargets, metadata, causes, diagnostics, stateName)
	accountsByID := make(map[string]providerconfig.Account, len(state.Desired.Accounts))
	for _, account := range state.Desired.Accounts {
		accountsByID[account.ID] = account
	}
	for i := range out.Accounts {
		account, found := accountsByID[out.Accounts[i].ID]
		if !found {
			continue
		}
		if label, repaired := providerconfig.RepairGeneratedAccountLabel(state.Desired, account); repaired {
			out.Accounts[i].Label = label
			for routeIndex := range out.Routes {
				if out.Routes[routeIndex].AccountID == account.ID && out.Routes[routeIndex].Label == account.Label {
					out.Routes[routeIndex].Label = label
				}
			}
			if r.log != nil {
				r.log.Debug("provider.account.label_repaired", "module", "providerhost", "operation_id", readOperationID,
					"decision", "regenerated_at_read", "cause", "legacy_replacement_separator", "label_kind", accountLabelKind(account, state.Desired))
			}
		}
	}
	r.projectRouteReadiness(ctx, readOperationID, snapshot.Revision, state.Desired, out.Routes)
	r.projectCompatLaneClasses(ctx, snapshot.Revision, state.Desired, &out)
	logCompatAccounts(r.log, out.Routes)
	if err := ctx.Err(); err != nil {
		return seam.ProviderTopology{}, adminReadFailure(err, "topology_context_cancelled")
	}
	if r.resources != nil {
		r.resources.annotateCredentialSources(ctx, snapshot, out.Credentials)
	}
	if !structural.Valid() {
		out.Holds = append(out.Holds, seam.ProviderTopologyHold{TargetID: "providers", Cause: "provider_structure_invalid"})
	}
	return out, nil
}

func projectTopology(snapshot config.Snapshot, state config.ProviderState,
	bindingTargets map[string]credentialauthority.ResolveTarget, metadata map[string]credentialauthority.ActivationMetadata,
	metadataCauses map[string]string, diagnostics providerruntime.Diagnostics, stateName seam.ProviderTopologyState) seam.ProviderTopology {
	d := state.Desired
	out := seam.ProviderTopology{SchemaVersion: seam.ProviderTopologySchema, ConfigRevision: snapshot.Revision,
		RuntimeRevision: diagnostics.ActiveRevision, RuntimeState: stateName}
	out.Vendors = make([]seam.ProviderTopologyVendor, 0, len(d.Vendors))
	for _, item := range d.Vendors {
		out.Vendors = append(out.Vendors, seam.ProviderTopologyVendor{ID: item.ID, Label: item.Label, Enabled: item.Enabled})
	}
	out.Accounts = make([]seam.ProviderTopologyAccount, 0, len(d.Accounts))
	for _, item := range d.Accounts {
		row := seam.ProviderTopologyAccount{ID: item.ID, VendorID: item.VendorID, Label: item.Label, Purpose: item.Purpose, Enabled: item.Enabled,
			ImageGeneration: item.ImageGeneration, PlanCreditPlan: seam.PlanCreditPlan(item.PlanCreditPlan), PlanCreditCustomAmount: item.PlanCreditCustomAmount}
		if item.PlanCreditBillingDay != nil {
			day := *item.PlanCreditBillingDay
			row.PlanCreditBillingDay = &day
		}
		out.Accounts = append(out.Accounts, row)
	}
	out.BillingLanes = make([]seam.ProviderTopologyBillingLane, 0, len(d.BillingLanes))
	for _, item := range d.BillingLanes {
		out.BillingLanes = append(out.BillingLanes, seam.ProviderTopologyBillingLane{ID: item.ID, Label: item.Label, IntendedClass: item.IntendedClass})
	}
	out.Credentials = make([]seam.ProviderTopologyCredential, 0, len(d.Credentials))
	for _, item := range d.Credentials {
		out.Credentials = append(out.Credentials, seam.ProviderTopologyCredential{ID: item.ID, AccountID: item.AccountID, SourceID: item.SourceID, Enabled: item.Enabled})
	}
	out.Routes = topologyRoutes(d, state.RouteGenerations, diagnostics)
	out.Bindings, out.Holds = topologyBindings(d, state.RouteGenerations, bindingTargets, metadata, metadataCauses, diagnostics,
		stateName, stateName == seam.TopologyStateActive)
	out.RuntimeBindings = topologyRuntimeBindings(diagnostics.Bindings)
	out.Resources = topologyResources(diagnostics.Resources)
	for _, resource := range out.Resources {
		if resource.RetirementFailed {
			out.Holds = append(out.Holds, seam.ProviderTopologyHold{TargetID: resource.RouteID, Cause: "runtime_retirement_failed"})
		}
	}
	for _, route := range d.Routes {
		if route.Enabled {
			if _, _, err := providerconfig.EffectiveRoutePolicy(route, d.Bindings); err != nil {
				out.Holds = append(out.Holds, seam.ProviderTopologyHold{TargetID: route.ID, Cause: "route_payer_or_mode_unresolved"})
			}
		}
	}
	sortTopology(out)
	return out
}

func topologyBindings(d providerconfig.Desired, generations map[string]int, targets map[string]credentialauthority.ResolveTarget,
	metadata map[string]credentialauthority.ActivationMetadata, metadataCauses map[string]string, diagnostics providerruntime.Diagnostics,
	stateName seam.ProviderTopologyState, activeFence bool) ([]seam.ProviderTopologyBinding, []seam.ProviderTopologyHold) {
	accounts, vendors, routes, refs := map[string]providerconfig.Account{}, map[string]providerconfig.Vendor{}, map[string]providerconfig.Route{}, map[string]providerconfig.CredentialReference{}
	lanes := map[string]providerconfig.BillingLane{}
	for _, v := range d.Accounts {
		accounts[v.ID] = v
	}
	for _, v := range d.Vendors {
		vendors[v.ID] = v
	}
	for _, v := range d.Routes {
		routes[v.ID] = v
	}
	for _, v := range d.Credentials {
		refs[v.ID] = v
	}
	for _, v := range d.BillingLanes {
		lanes[v.ID] = v
	}
	runtime := map[string]providerruntime.BindingSnapshot{}
	for _, row := range diagnostics.Bindings {
		runtime[string(row.Binding.ModelBindingID)] = row
	}
	out := make([]seam.ProviderTopologyBinding, 0, len(d.Bindings))
	holds := []seam.ProviderTopologyHold{}
	for _, item := range d.Bindings {
		route := routes[item.RouteID]
		account := accounts[route.AccountID]
		vendor := vendors[account.VendorID]
		lane := lanes[item.BillingLaneID]
		row := seam.ProviderTopologyBinding{ID: item.ID, RouteID: item.RouteID, AccountID: route.AccountID, RouteTypeID: route.TypeID, RouteGeneration: generations[route.ID], VendorModelID: item.VendorModelID, Mode: item.Mode, BillingLaneID: item.BillingLaneID, Label: item.Label, Enabled: item.Enabled, Status: seam.TopologyBindingConfigured}
		target, targetOK := targets[item.ID]
		if targetOK {
			row.CredentialReferenceID = target.ReferenceID
			if meta, found := metadata[metadataKey(target)]; found {
				target = meta.Target
				row.SourceRevision = target.ExpectedSourceRevision
				row.ReferenceRevision = target.ExpectedReferenceRevision
				row.GrantRevision = target.ExpectedGrantRevision
				row.CredentialGeneration = valueOrZero(meta.Target.ExpectedGeneration)
				row.ResolverRevision = meta.ResolverRevision
				row.SubjectNamespace = string(meta.SubjectNamespace)
			}
		}
		enabledChain := item.Enabled && route.Enabled && account.Enabled && vendor.Enabled && refs[route.CredentialID].Enabled
		cause := ""
		if enabledChain {
			if metadataCauses[route.ID] != "" {
				cause = metadataCauses[route.ID]
			} else if stateName == seam.TopologyStateUnavailable {
				cause = "runtime_unavailable"
			} else if diagnostics.Closed {
				cause = "runtime_closed"
			} else if diagnostics.Held {
				cause = "runtime_held"
			} else if diagnostics.ActiveRevision == 0 {
				cause = "runtime_not_published"
			} else if !activeFence {
				cause = "runtime_revision_mismatch"
			}
			if cause == "" {
				active, exists := runtime[item.ID]
				if !targetOK || !exists || !runtimeMatches(row, target, metadata, active, account, vendor, lane) {
					cause = "runtime_binding_missing"
				} else {
					row.Status = seam.TopologyBindingActivated
				}
			}
		}
		if cause != "" {
			row.Status = seam.TopologyBindingHeld
			row.HoldCause = cause
			holds = append(holds, seam.ProviderTopologyHold{TargetID: item.ID, Cause: cause})
		}
		out = append(out, row)
	}
	return out, holds
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func runtimeMatches(configured seam.ProviderTopologyBinding, target credentialauthority.ResolveTarget, metadata map[string]credentialauthority.ActivationMetadata,
	active providerruntime.BindingSnapshot, account providerconfig.Account, vendor providerconfig.Vendor, lane providerconfig.BillingLane) bool {
	c := active.Binding
	if string(c.ModelBindingID) != configured.ID || string(c.AccountID) != configured.AccountID || string(c.RouteInstanceID) != configured.RouteID || string(c.RouteTypeID) != configured.RouteTypeID || c.RouteGeneration != configured.RouteGeneration || c.VendorModelID != configured.VendorModelID || c.ExecutionMode != configured.Mode || string(active.CredentialReference) != configured.CredentialReferenceID || active.CredentialGeneration != configured.CredentialGeneration || active.Metadata.VendorID != vendor.ID || active.Metadata.AccountLabel != account.Label || active.Metadata.BillingLaneID != lane.ID || active.Metadata.IntendedClass != lane.IntendedClass || active.Metadata.ConfiguredAuthSource != target.ExpectedCredentialClass {
		return false
	}
	if target.ExpectedGeneration == nil || *target.ExpectedGeneration != active.CredentialGeneration {
		return false
	}
	if _, ok := metadata[metadataKey(target)]; !ok {
		return false
	}
	if configured.Mode != seam.ExecutionModeNativeAgent && !active.NativeHome.IsZero() {
		return false
	}
	if configured.RouteTypeID == providerconfig.RouteTypeOpenAISubscriptionAppServer {
		expectedHome, err := seam.NewCodexAccountHomeAffinity(seam.OpaqueID(configured.AccountID))
		if err != nil || active.NativeHome != expectedHome {
			return false
		}
	}
	return true
}
