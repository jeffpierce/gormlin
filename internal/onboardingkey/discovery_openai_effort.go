package onboardingkey

import (
	"log/slog"
	"sort"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// openAIEffortTally counts the effort basis given to one OpenAI inventory, for
// the discovery summary line.
type openAIEffortTally struct {
	kinds    map[string]int
	inferred []string
}

// attachOpenAIEfforts attaches effort facts to one decoded OpenAI inventory
// and logs how many models got each basis.
func attachOpenAIEfforts(models []seam.ProviderModel) {
	tally := &openAIEffortTally{}
	for i := range models {
		attachOpenAIEffort(&models[i], tally)
	}
	tally.log(len(models))
}

// attachOpenAIEffort gives every OpenAI API model its reasoning-effort facts
// and their basis (contracts/catalog/openai-effort-capabilities.v1.json),
// because /v1/models reports none. Effort facts a provider reported itself
// are never replaced.
func attachOpenAIEffort(model *seam.ProviderModel, tally *openAIEffortTally) {
	if model.Capabilities != nil && model.Capabilities.Effort != nil {
		return
	}
	match, err := catalog.OpenAIEffortFor(model.ID)
	if err != nil {
		slog.Error("provider model effort catalog unavailable", "effect", "OpenAI models keep their reported reasoning-effort facts; none are filled in from the catalog", "module", string(seam.ModuleModelDiscovery),
			"provider", "openai", "model_id", model.ID, "cause", err.Error())
		return
	}
	if model.Capabilities == nil {
		model.Capabilities = &seam.ModelCapabilities{}
	}
	model.Capabilities.Effort = match.Capability
	if tally != nil {
		if tally.kinds == nil {
			tally.kinds = map[string]int{}
		}
		tally.kinds[match.Kind]++
		if match.Kind == seam.EffortBasisFamily || match.Rule == "dated_snapshot" || match.Rule == "fine_tune" {
			tally.inferred = append(tally.inferred, model.ID)
		}
	}
	slog.Debug("provider model effort basis applied", "module", string(seam.ModuleModelDiscovery),
		"provider", "openai", "model_id", model.ID, "basis", match.Kind, "basis_model", match.Entry,
		"match_rule", match.Rule, "levels", match.Levels, "default", match.Default, "catalog_fetched", match.Fetched)
}

func (t *openAIEffortTally) log(total int) {
	if t == nil {
		return
	}
	sort.Strings(t.inferred)
	inferred := t.inferred
	if len(inferred) > 24 {
		inferred = inferred[:24]
	}
	slog.Debug("provider model effort bases summarized", "module", string(seam.ModuleModelDiscovery),
		"provider", "openai", "models", total, "published", t.kinds[seam.EffortBasisPublished],
		"unpublished", t.kinds[seam.EffortBasisUnpublished], "family", t.kinds[seam.EffortBasisFamily],
		"not_reasoning", t.kinds[seam.EffortBasisNotReasoning], "effort_not_accepted", t.kinds[seam.EffortBasisNotAccepted],
		"unrecognized", t.kinds[seam.EffortBasisUnrecognized], "inferred_ids", inferred, "inferred_total", len(t.inferred))
}
