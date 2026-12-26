package providerhost

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/ollamalocal"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ollamaRoutes are the enabled routes of enabled accounts that send to the
// local Ollama key (ollamalocal.Key).
func ollamaRoutes(state *config.ProviderState, key string) (routes []providerconfig.Route) {
	if state == nil {
		return nil
	}
	enabled := map[string]bool{}
	for _, account := range state.Desired.Accounts {
		enabled[account.ID] = account.Enabled
	}
	for _, route := range state.Desired.Routes {
		if !route.Enabled || !enabled[route.AccountID] ||
			route.TypeID != providerconfig.RouteTypeOllamaLocalProxy && route.TypeID != providerconfig.RouteTypeOllamaSubscriptionLocalRelay {
			continue
		}
		if base, err := decodeHTTPBaseURL(route.TypeID, route.Settings); err == nil && ollamalocal.Key(base) == key {
			routes = append(routes, route)
		}
	}
	return routes
}

// ollamaUse reads from the settings what the person uses a local Ollama for.
// The settings name a local embedder by default, so the Palace counts only
// when the person changed that, or when it holds vectors that model made.
func ollamaUse(authority *config.Authority) func(string) ollamalocal.Use {
	unset := config.PathDefaults()
	return func(key string) ollamalocal.Use {
		cfg := authority.Current().Config
		embeds := cfg.MemoryEmbeddingAccountID == "" && ollamalocal.Key(cfg.MemoryEmbeddingOllamaURL) == key
		if embeds && cfg.MemoryEmbeddingOllamaURL == unset.MemoryEmbeddingOllamaURL && cfg.MemoryEmbeddingModel == unset.MemoryEmbeddingModel {
			made := ollamalocal.PalaceVectors.Load()
			embeds = made != nil && (*made)(cfg.MemoryEmbeddingModel)
		}
		return ollamalocal.Use{Models: len(ollamaRoutes(cfg.Providers, key)) > 0, Palace: embeds}
	}
}

// SetStateChangeSink takes the sink ollamaReturned tells the pages through.
func (r *Resources) SetStateChangeSink(sink seam.StateChangeSink) {
	r.recovery.mu.Lock()
	r.recovery.sink = sink
	r.recovery.mu.Unlock()
}

// ollamaReturned reconnects each route of the local Ollama key that is
// unavailable, reads its model list again and has the pages read theirs.
func (r *routeRecovery) ollamaReturned(key string) {
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.workers.Add(1)
	sink := r.sink
	r.mu.Unlock()
	defer r.workers.Done()
	started, failed := time.Now(), 0
	routes := ollamaRoutes(r.authority.Current().Config.Providers, key)
	for _, route := range routes {
		// The first try can join an attempt that began before Ollama was back.
		if r.listAgain(route) != nil && r.listAgain(route) != nil {
			failed++ // the attempt's own line names the cause
		}
	}
	diag.LogDurable(r.log, "Ollama model lists read again", "module", "providerhost", "cause", "ollama_answers_again", "address", key,
		"routes_listed", len(routes)-failed, "routes_not_listed", failed, "elapsed_ms", time.Since(started).Milliseconds())
	if sink != nil {
		sink.Changed(seam.StateTopicConfig, seam.StateScopeGlobal, int64(r.authority.Current().Revision))
	}
}

func (r *routeRecovery) listAgain(route providerconfig.Route) error {
	if err := r.resources.ReactivateRoutes(r.ctx, r.authority, []string{route.ID}); err != nil {
		return err
	}
	snapshot := r.authority.Current() // a reconnected route has a new generation
	_, err := r.resources.ModelDiscovery.RefreshRoute(r.ctx, snapshot.Revision, modeldiscovery.RouteCoordinate{
		AccountID: seam.OpaqueID(route.AccountID), RouteInstanceID: seam.OpaqueID(route.ID), RouteTypeID: seam.OpaqueID(route.TypeID),
		RouteGeneration:     snapshot.Config.Providers.RouteGenerations[route.ID],
		CredentialReference: seam.CredentialReferenceID(route.CredentialID)})
	return err
}
