package providerhost

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *ModelAdmin) RemoveModelBinding(ctx context.Context, request seam.ProviderModelRemove, endpoint seam.SurfaceEndpoint) (seam.ProviderModelRemoveReply, error) {
	var out seam.ProviderModelRemoveReply
	if ctx == nil || a == nil || a.db == nil || a.config == nil || a.resources == nil || a.resources.Activation == nil || a.resources.Runtime == nil || a.resources.Credentials == nil {
		return out, modelError(seam.CodeRouteUnavailable, "model_admin_unavailable")
	}
	if !validRemoveModelRequest(request, endpoint) {
		return out, modelError(seam.CodeProtocolUnqualified, "model_request_invalid")
	}
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-ctx.Done():
		return out, modelError(seam.CodeCancelled, "model_command_cancelled")
	}
	started := time.Now()
	digest := removeModelRequestDigest(request, endpoint.PrincipalID)
	command, found, err := a.readRemoveIntent(ctx, request, endpoint.PrincipalID, digest)
	if err != nil {
		return out, err
	}
	if !found {
		command, err = a.prepareRemoveModelCommand(ctx, request, endpoint)
		if err != nil {
			return out, err
		}
		command, err = a.saveRemoveIntent(ctx, request, endpoint.PrincipalID, digest, command)
		if err != nil {
			return out, err
		}
	}
	a.log.Info("model binding removal admitted", "module", "config", "receipt", true, "command_id", request.CommandID,
		"binding_id", request.TargetBinding.ModelBindingID, "route_id", request.TargetBinding.RouteInstanceID,
		"route_generation", request.TargetBinding.RouteGeneration, "expected_revision", request.ExpectedRevision, "replayed_intent", found)
	receipt, err := a.resources.Activation.ApplyProviders(ctx, command)
	if err != nil {
		a.log.Warn("model binding removal unconfirmed", "module", "config", "receipt", true, "command_id", request.CommandID, "cause", "activation_unconfirmed", "elapsed_ms", time.Since(started).Milliseconds())
		return out, modelError(seam.CodeRouteUnavailable, "model_activation_unconfirmed")
	}
	if receipt.CommandID != request.CommandID || receipt.Outcome != "applied" || receipt.ReceiptID == "" || receipt.ResultingRevision != request.ExpectedRevision+1 {
		return out, modelError(seam.CodeRouteUnavailable, "model_receipt_unconfirmed")
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(readCtx)
	if err != nil {
		return out, modelError(seam.CodeRouteUnavailable, "model_readback_unavailable")
	}
	if topology.ConfigRevision < receipt.ResultingRevision {
		return out, modelError(seam.CodeRouteUnavailable, "model_readback_stale")
	}
	if !found || topology.ConfigRevision == receipt.ResultingRevision {
		if topology.ConfigRevision != receipt.ResultingRevision || topology.RuntimeRevision != receipt.ResultingRevision ||
			topology.RuntimeState != seam.TopologyStateActive || topologyHasBinding(topology, request.TargetBinding.ModelBindingID) {
			return out, modelError(seam.CodeRouteUnavailable, "model_removal_readback_unconfirmed")
		}
	}
	out = seam.ProviderModelRemoveReply{SchemaVersion: seam.ProviderModelRemoveSchema, CommandID: request.CommandID, ReceiptID: receipt.ReceiptID,
		ResultingRevision: receipt.ResultingRevision, ModelBindingID: string(request.TargetBinding.ModelBindingID), Topology: topology}
	a.log.Info("model binding removal observed", "module", "config", "receipt", true, "command_id", request.CommandID, "receipt_id", receipt.ReceiptID,
		"resulting_revision", receipt.ResultingRevision, "current_revision", topology.ConfigRevision, "runtime_state", topology.RuntimeState, "elapsed_ms", time.Since(started).Milliseconds())
	return out, nil
}

func topologyHasBinding(topology seam.ProviderTopology, id seam.OpaqueID) bool {
	for _, binding := range topology.Bindings {
		if binding.ID == string(id) {
			return true
		}
	}
	return false
}

func (a *ModelAdmin) prepareRemoveModelCommand(ctx context.Context, request seam.ProviderModelRemove, endpoint seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(ctx)
	if err != nil {
		return zero, modelError(seam.CodeRouteUnavailable, "model_topology_unavailable")
	}
	if topology.ConfigRevision != request.ExpectedRevision || topology.RuntimeRevision != request.ExpectedRevision || topology.RuntimeState != seam.TopologyStateActive {
		return zero, modelError(seam.CodeConfigStale, "model_revision_changed")
	}
	if !removeTargetMatches(topology, request) {
		return zero, modelError(seam.CodeConfigConflict, "model_target_changed")
	}
	snapshot, err := a.config.Read(ctx)
	if err != nil || snapshot.Revision != request.ExpectedRevision || snapshot.Config.Providers == nil {
		return zero, modelError(seam.CodeConfigStale, "model_revision_changed")
	}
	state := snapshot.Config.Providers.DeepCopy()
	if err = a.refuseReferencedRemoval(ctx, snapshot, state.Desired, request.TargetBinding.ModelBindingID); err != nil {
		return zero, err
	}
	if !removeLastEnabledBindingAllowed(state.Desired, string(request.TargetBinding.ModelBindingID)) {
		return zero, modelError(seam.CodeConfigConflict, "model_last_enabled_binding")
	}
	state.Desired.Bindings = removeBinding(state.Desired.Bindings, string(request.TargetBinding.ModelBindingID))
	state.Desired.DisplayOrder = removeDisplayOrder(state.Desired.DisplayOrder, string(request.TargetBinding.ModelBindingID))
	snapshot.Config.Providers = &state
	command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, "", request.CommandID, "gui", &endpoint)
	if err != nil {
		return zero, modelError(seam.CodeConfigInvalid, "model_candidate_invalid")
	}
	return command, nil
}
