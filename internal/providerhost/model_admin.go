package providerhost

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ModelAdmin freezes a narrow operator intent before handing the full graph to
// the existing activation owner. Its gate is context-aware; activation retains
// the process-wide publication/CAS boundary shared with other mutations.
type ModelAdmin struct {
	db        *homes.Homes
	config    *config.Authority
	resources *Resources
	log       *slog.Logger
	gate      chan struct{}
}

func NewModelAdmin(db *homes.Homes, authority *config.Authority, resources *Resources, log *slog.Logger) seam.ProviderModelAdmin {
	if log == nil {
		log = slog.Default()
	}
	return &ModelAdmin{db: db, config: authority, resources: resources, log: log, gate: make(chan struct{}, 1)}
}

// AddModelBinding refuses: binding creation is retired.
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
	a.log.Info("new provider model-binding command refused", "module", "config", "command_id", request.CommandID,
		"route_id", request.BaseBinding.RouteInstanceID, "cause", "binding_creation_retired")
	return out, retiredBindingCreation()
}
