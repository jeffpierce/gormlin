package gemini

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discoveryTally reports provider method facts separately from advisory
// family notes. Model IDs are public catalog names, never secrets.
type discoveryTally struct {
	listed, withoutGenerateContent, advisoryNotes, thinking, levelControl, budgetControl, summariesOnly int
	methodExcludedSample, advisorySample                                                                []string
}

func newDiscoveryTally() *discoveryTally { return &discoveryTally{} }

func (t *discoveryTally) methodExcluded(modelID string) {
	t.withoutGenerateContent++
	if len(t.methodExcludedSample) < 16 {
		t.methodExcludedSample = append(t.methodExcludedSample, modelID)
	}
}

func (t *discoveryTally) record(model seam.ProviderModel, profile chatProfile) {
	t.listed++
	if profile.note != "" {
		t.advisoryNotes++
		if len(t.advisorySample) < 16 {
			t.advisorySample = append(t.advisorySample, model.ID)
		}
	}
	if model.Capabilities == nil || model.Capabilities.Effort == nil {
		return
	}
	t.thinking++
	switch thinkingControlFor(model.ID).kind {
	case "level":
		t.levelControl++
	case "budget":
		t.budgetControl++
	default:
		t.summariesOnly++
	}
}

func (t *discoveryTally) log(ctx context.Context, requestID string) {
	log := slog.Default().With("module", string(seam.ModuleProviderGemini))
	log.InfoContext(ctx, "gemini model inventory read", "receipt", true, "request_id", requestID,
		"generate_content_models", t.listed, "models_without_generate_content", t.withoutGenerateContent,
		"method_excluded_sample_size", len(t.methodExcludedSample), "advisory_name_family_models", t.advisoryNotes,
		"advisory_sample_size", len(t.advisorySample), "thinking_models", t.thinking, "thinking_level_control", t.levelControl,
		"thinking_budget_control", t.budgetControl, "thinking_summaries_only", t.summariesOnly)
	if !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	log.DebugContext(ctx, "gemini model diagnostic sample", "sample_limit", 16,
		"method_excluded_model_ids", t.methodExcludedSample, "advisory_name_family_model_ids", t.advisorySample)
}
