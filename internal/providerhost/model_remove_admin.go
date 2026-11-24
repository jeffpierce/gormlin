package providerhost

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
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
	receipt, err := a.applyModelRemoval(ctx, request, endpoint)
	if err != nil {
		return out, err
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(readCtx)
	if err != nil {
		return out, modelError(seam.CodeRouteUnavailable, "model_readback_unavailable")
	}
	out = seam.ProviderModelRemoveReply{SchemaVersion: seam.ProviderModelRemoveSchema, CommandID: request.CommandID, ReceiptID: receipt.ReceiptID,
		ResultingRevision: receipt.ResultingRevision, ModelBindingID: string(request.TargetBinding.ModelBindingID), Topology: topology}
	a.log.Info("model binding removal observed", "module", "config", "receipt", true, "command_id", request.CommandID, "receipt_id", receipt.ReceiptID,
		"resulting_revision", receipt.ResultingRevision, "current_revision", topology.ConfigRevision, "runtime_state", topology.RuntimeState, "elapsed_ms", time.Since(started).Milliseconds())
	return out, nil
}

func (a *ModelAdmin) applyModelRemoval(ctx context.Context, request seam.ProviderModelRemove, endpoint seam.SurfaceEndpoint) (config.ProviderCommandReceipt, error) {
	var receipt config.ProviderCommandReceipt
	for attempt := 1; attempt <= 3; attempt++ {
		command, err := a.prepareRemoveModelCommand(ctx, request, endpoint)
		if err != nil {
			_, cause := enrollmentFailureCategory(err)
			if cause != "model_snapshot_moved" {
				return receipt, err
			}
		} else {
			a.log.Info("model binding removal admitted", "module", "config", "receipt", true, "command_id", request.CommandID,
				"binding_id", request.TargetBinding.ModelBindingID, "route_id", request.TargetBinding.RouteInstanceID,
				"route_generation", request.TargetBinding.RouteGeneration, "config_revision", command.Config.ExpectedRevision, "attempt", attempt)
			receipt, err = a.resources.Activation.ApplyProviders(ctx, command)
			if err == nil {
				return receipt, nil
			}
			if !a.removalRevisionRace(command.Config.ExpectedRevision, receipt, err) {
				code, cause := enrollmentFailureCategory(err)
				a.log.Warn("model binding removal activation failed", "module", "config", "receipt", true, "command_id", request.CommandID,
					"receipt_id", receipt.ReceiptID, "cause", cause, "error_code", code)
				if receipt.ReceiptID != "" || provideractivation.PendingSettlement(err) != nil {
					return receipt, modelError(seam.CodeRouteUnavailable, "model_activation_unconfirmed")
				}
				return receipt, err
			}
		}
		a.log.Info("model binding removal rebuilding against current settings", "module", "config", "command_id", request.CommandID, "attempt", attempt, "cause", err)
		if err = ctx.Err(); err != nil {
			return receipt, err
		}
	}
	return receipt, modelError(seam.CodeConfigStale, "model_revision_changed")
}

func (a *ModelAdmin) removalRevisionRace(expectedRevision uint64, receipt config.ProviderCommandReceipt, err error) bool {
	if receipt.ReceiptID != "" || provideractivation.PendingSettlement(err) != nil {
		return false
	}
	var runtimeErr *providerruntime.Error
	if errors.As(err, &runtimeErr) && runtimeErr.Code == "ERR-RUNTIME-REVISION-STALE" {
		return true
	}
	code, cause := enrollmentFailureCategory(err)
	switch cause {
	case "provider_revision_changed", "provider_command_revision_changed":
		return code == string(seam.CodeConfigStale)
	case "provider_runtime_not_ready":
		live := a.resources.Runtime.Diagnostics()
		return !live.Closed && !live.Held && live.ActiveRevision > expectedRevision
	}
	return false
}

func (a *ModelAdmin) prepareRemoveModelCommand(ctx context.Context, request seam.ProviderModelRemove, endpoint seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(ctx)
	if err != nil {
		return zero, modelError(seam.CodeRouteUnavailable, "model_topology_unavailable")
	}
	if topology.RuntimeState != seam.TopologyStateActive {
		return zero, modelError(seam.CodeRouteUnavailable, "model_topology_unavailable")
	}
	snapshot, err := a.config.Read(ctx)
	if err != nil {
		return zero, err
	}
	if snapshot.Revision != topology.ConfigRevision {
		return zero, modelError(seam.CodeConfigStale, "model_snapshot_moved")
	}
	if snapshot.Config.Providers == nil || !removeTargetMatches(topology, request) {
		return zero, modelError(seam.CodeConfigConflict, "model_target_changed")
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
	command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, request.CommandID, "gui", &endpoint)
	if err != nil {
		return zero, modelError(seam.CodeConfigInvalid, "model_candidate_invalid")
	}
	return command, nil
}
