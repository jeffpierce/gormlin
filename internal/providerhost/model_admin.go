package providerhost

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelAdmin freezes a narrow operator intent before handing the full graph to
// the existing activation owner. Its gate is context-aware; activation retains
// the process-wide publication/CAS boundary shared with other mutations.
type ModelAdmin struct {
	db        *ledger.Ledger
	config    *config.Authority
	resources *Resources
	log       *slog.Logger
	gate      chan struct{}
}

func NewModelAdmin(db *ledger.Ledger, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderModelAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &ModelAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1)}
}

func (a *ModelAdmin) AddModelBinding(ctx context.Context, request seam.ProviderModelAdd, endpoint seam.SurfaceEndpoint) (seam.ProviderModelAddReply, error) {
	var out seam.ProviderModelAddReply
	if ctx == nil || a == nil || a.db == nil || a.config == nil || a.resources == nil || a.resources.Activation == nil || a.resources.Runtime == nil || a.resources.Credentials == nil {
		return out, modelError(seam.CodeRouteUnavailable, "model_admin_unavailable")
	}
	if !validModelRequest(request, endpoint) {
		return out, modelError(seam.CodeProtocolUnqualified, "model_request_invalid")
	}
	select {
	case a.gate <- struct{}{}:
		defer func() { <-a.gate }()
	case <-ctx.Done():
		return out, modelError(seam.CodeCancelled, "model_command_cancelled")
	}
	started := time.Now()
	digest := modelRequestDigest(request, endpoint.PrincipalID)
	command, found, err := a.readModelIntent(ctx, request, endpoint.PrincipalID, digest)
	if err != nil {
		return out, err
	}
	if !found {
		a.log.Info("new provider model-binding command refused", "module", "config", "command_id", request.CommandID,
			"route_id", request.BaseBinding.RouteInstanceID, "cause", "binding_creation_retired")
		return out, retiredBindingCreation()
	}
	a.log.Info("model binding command admitted", "module", "config", "receipt", true, "command_id", request.CommandID,
		"binding_id", request.ModelBindingID, "route_id", request.BaseBinding.RouteInstanceID,
		"route_generation", request.BaseBinding.RouteGeneration, "expected_revision", request.ExpectedRevision, "replayed_intent", found)
	receipt, err := a.resources.Activation.ApplyProviders(ctx, command)
	if err != nil {
		a.log.Warn("model binding activation unconfirmed", "module", "config", "receipt", true, "command_id", request.CommandID,
			"cause", "activation_unconfirmed", "elapsed_ms", time.Since(started).Milliseconds())
		return out, modelError(seam.CodeRouteUnavailable, "model_activation_unconfirmed")
	}
	if receipt.CommandID != request.CommandID || receipt.Outcome != "applied" || receipt.ReceiptID == "" || receipt.ResultingRevision != request.ExpectedRevision+1 {
		return out, modelError(seam.CodeRouteUnavailable, "model_receipt_unconfirmed")
	}
	// A caller timeout after commit must not turn a known receipt into a guessed
	// current state. Use a bounded local read; a failed read leaves an exact retry.
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(readCtx)
	if err != nil {
		return out, modelError(seam.CodeRouteUnavailable, "model_readback_unavailable")
	}
	out = seam.ProviderModelAddReply{SchemaVersion: seam.ProviderModelAddSchema, CommandID: request.CommandID,
		ReceiptID: receipt.ReceiptID, ResultingRevision: receipt.ResultingRevision, ModelBindingID: request.ModelBindingID, Topology: topology}
	a.log.Info("model binding command observed", "module", "config", "receipt", true, "command_id", request.CommandID,
		"receipt_id", receipt.ReceiptID, "resulting_revision", receipt.ResultingRevision,
		"current_revision", topology.ConfigRevision, "runtime_state", topology.RuntimeState, "elapsed_ms", time.Since(started).Milliseconds())
	return out, nil
}

func (a *ModelAdmin) prepareModelCommand(ctx context.Context, request seam.ProviderModelAdd, endpoint seam.SurfaceEndpoint) (provideractivation.ProviderCommand, error) {
	var zero provideractivation.ProviderCommand
	topology, err := NewAdminReader(a.config, a.resources).ReadProviderTopology(ctx)
	if err != nil {
		return zero, modelError(seam.CodeRouteUnavailable, "model_topology_unavailable")
	}
	if topology.ConfigRevision != request.ExpectedRevision || topology.RuntimeRevision != request.ExpectedRevision || topology.RuntimeState != seam.TopologyStateActive {
		return zero, modelError(seam.CodeConfigStale, "model_revision_changed")
	}
	if !modelBaseMatches(topology, request) {
		return zero, modelError(seam.CodeConfigConflict, "model_base_changed")
	}
	if err = a.validateModelSelection(ctx, request); err != nil {
		return zero, err
	}
	snapshot, err := a.config.Read(ctx)
	if err != nil || snapshot.Revision != request.ExpectedRevision || snapshot.Config.Providers == nil {
		return zero, modelError(seam.CodeConfigStale, "model_revision_changed")
	}
	state := snapshot.Config.Providers.DeepCopy()
	for _, binding := range state.Desired.Bindings {
		if binding.ID == request.ModelBindingID {
			return zero, modelError(seam.CodeConfigConflict, "model_binding_exists")
		}
	}
	state.Desired.Bindings = append(state.Desired.Bindings, providerconfig.Binding{
		ID: request.ModelBindingID, RouteID: string(request.BaseBinding.RouteInstanceID), VendorModelID: request.VendorModelID,
		Mode: request.BaseBinding.ExecutionMode, BillingLaneID: request.BillingLaneID, Label: request.Label, Enabled: true})
	if len(state.Desired.DisplayOrder) > 0 {
		state.Desired.DisplayOrder = append(state.Desired.DisplayOrder, request.ModelBindingID)
	}
	if tooManyTopologyRows(state.Desired) {
		return zero, modelError(seam.CodeConfigInvalid, "model_binding_capacity")
	}
	snapshot.Config.Providers = &state
	command, err := buildNormalizedCommand(ctx, snapshot, a.resources.Credentials, "", request.CommandID, "gui", &endpoint)
	if err != nil {
		return zero, modelError(seam.CodeConfigInvalid, "model_candidate_invalid")
	}
	return command, nil
}
