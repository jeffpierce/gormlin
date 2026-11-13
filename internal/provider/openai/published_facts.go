package openai

import (
	"context"
	"log/slog"
	"slices"
	"sort"

	"github.com/jeffpierce/gormlin/internal/provider/openai/documentedlimits"
	"github.com/jeffpierce/gormlin/internal/provider/openai/modelpage"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachPublishedFacts gives each listed model what its own OpenAI model page
// states: input modalities, reasoning-effort levels and default, the input
// limit and the long-context price tier. /v1/models reports none of these.
// The project lead, 2026-11-10: use what the vendor publishes about its models, not a
// table copied from it. The copied tables still answer for a model whose page
// could not be read (the embedded effort catalog, attached before this runs,
// and documentedlimits' table); how many models that was is logged here.
//
// The pages are public and fetched over the route's own transport; the
// account's credential is applied only to the listing request, so none is
// sent to the documentation host.
func (a *Adapter) attachPublishedFacts(ctx context.Context, models []seam.ProviderModel) {
	ids := make([]string, len(models))
	for i := range models {
		ids[i] = models[i].ID
	}
	facts, causes := modelpage.Read(ctx, a.client, ids)
	images, efforts, limits := 0, 0, 0
	for i := range models {
		model := &models[i]
		found, ok := facts[model.ID]
		if !ok {
			continue
		}
		page := modelpage.PageID(model.ID)
		if model.Capabilities == nil {
			model.Capabilities = &seam.ModelCapabilities{}
		}
		if len(found.InputModalities) > 0 {
			model.Capabilities.InputModalities = found.InputModalities
			if slices.Contains(found.InputModalities, "image") {
				images++
			}
		}
		if len(found.EffortLevels) > 0 {
			model.Capabilities.Effort = publishedEffort(page, found, model.Capabilities.Effort)
			efforts++
		}
		if tokens, derived := found.InputLimit(); tokens > 0 {
			documentedlimits.Observe(model.ID, modelpage.URL(page), tokens, derived, found.LongContextTier)
			limits++
		}
		if found.MaxOutputTokens > 0 {
			output := found.MaxOutputTokens
			model.OutputTokenLimit = &output
		}
	}
	sample := make([]string, 0, 8)
	for id, cause := range causes {
		sample = append(sample, id+": "+cause)
	}
	sort.Strings(sample)
	if len(sample) > 8 {
		sample = sample[:8]
	}
	log := a.log
	if log == nil {
		log = slog.Default()
	}
	log.Info("openai model pages read", "module", "provider.openai", "receipt", true, "models", len(models),
		"pages_read", len(facts), "accept_images", images, "effort_from_page", efforts, "input_limit_from_page", limits,
		"not_read", len(causes), "not_read_sample", sample)
}

// publishedEffort is the effort capability a model page states. A page that
// marks no default (gpt-6-astra lists its levels without one) keeps the
// default already attached, when the page lists that level.
func publishedEffort(page string, facts modelpage.Facts, attached *seam.ModelEffortCapability) *seam.ModelEffortCapability {
	yes := true
	capability := &seam.ModelEffortCapability{Supported: &yes, Default: facts.EffortDefault,
		Levels: make(map[string]seam.ModelCapabilitySupport, len(facts.EffortLevels)),
		Basis:  &seam.ModelEffortBasis{Kind: seam.EffortBasisPublished, Model: page, SourceURL: modelpage.URL(page)}}
	for _, level := range facts.EffortLevels {
		supported := true
		capability.Levels[level] = seam.ModelCapabilitySupport{Supported: &supported}
	}
	if capability.Default == "" && attached != nil {
		if _, listed := capability.Levels[attached.Default]; listed {
			capability.Default = attached.Default
		}
	}
	return capability
}
