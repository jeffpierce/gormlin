package modeldiscovery

import (
	"log/slog"
	"reflect"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// reresolveOpenAIEffort replaces a retained OpenAI API inventory's effort
// facts with this build's catalog decision. OpenAI's /v1/models reports no
// effort facts, so the embedded catalog (contracts/catalog) is their only
// source, and an inventory keeps whatever the build that observed it decided.
// Re-resolving at read time makes sends (headless work included), acceptance
// receipts and inventory reads agree with the current catalog, and with the
// composer's live listing, before any refresh: an inventory saved by build 190
// (four exact IDs, no basis) or by an older catalog stops sending no effort for
// models this build knows. Other routes are untouched, including Codex, whose
// listing reports its own effort facts.
func (a *Authority) reresolveOpenAIEffort(o *RouteObservation) {
	if o != nil {
		a.reresolveOpenAIModels(o.Route.RouteTypeID, o.Route.RouteInstanceID, o.ID, o.Models)
	}
}

// reresolveOpenAIBindingEffort is the same decision for the binding-scoped
// inventory read by gormlin.provider.models.read.v1.
func (a *Authority) reresolveOpenAIBindingEffort(o *Observation) {
	if o != nil {
		a.reresolveOpenAIModels(o.Binding.RouteTypeID, o.Binding.RouteInstanceID, o.ID, o.Models)
	}
}

func (a *Authority) reresolveOpenAIModels(routeType, routeInstance, observation seam.OpaqueID, models []seam.ProviderModel) {
	if string(routeType) != providerconfig.RouteTypeOpenAIAPIHTTP || len(models) == 0 {
		return
	}
	reresolveOpenAIImageOutput(routeType, models)
	var changed []string
	for i := range models {
		model := &models[i]
		match, err := catalog.OpenAIEffortFor(model.ID)
		if err != nil {
			a.logger().Error("route model effort catalog unavailable", "effect", "OpenAI models keep their reported reasoning-effort facts; none are filled in from the catalog", "module", "modeldiscovery",
				"route_instance_id", routeInstance, "observation_id", observation, "cause", err.Error())
			return
		}
		var stored *seam.ModelEffortCapability
		if model.Capabilities != nil {
			stored = model.Capabilities.Effort
		}
		// A retained published effort is what the model's own page stated when
		// discovery read it (openai/published_facts.go). The catalog is a copy
		// of those pages and must not replace the page: on 2026-11-10 it listed
		// gpt-6.1-terra as low/medium/high while the page stated six levels.
		if stored != nil && stored.Basis != nil && stored.Basis.Kind == seam.EffortBasisPublished {
			continue
		}
		if reflect.DeepEqual(stored, match.Capability) {
			continue
		}
		if model.Capabilities == nil {
			model.Capabilities = &seam.ModelCapabilities{}
		}
		model.Capabilities.Effort = match.Capability
		changed = append(changed, model.ID)
	}
	if len(changed) == 0 {
		return
	}
	sort.Strings(changed)
	sample := changed
	if len(sample) > 16 {
		sample = sample[:16]
	}
	a.logger().Debug("route model effort facts re-resolved from catalog", "module", "modeldiscovery",
		"route_instance_id", routeInstance, "observation_id", observation, "models", len(models),
		"changed", len(changed), "changed_ids", sample, "reason", "retained_inventory_predates_catalog")
}

func (a *Authority) logger() *slog.Logger {
	if a == nil || a.log == nil {
		return slog.Default()
	}
	return a.log
}
