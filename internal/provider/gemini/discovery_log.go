package gemini

import (
	"context"
	"log/slog"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discoveryTally explains the inventory decisions: which listed models are
// chat choices, which are not and why, and which thinking control each
// thinking model gets. Model IDs are public catalog names, never secrets.
type discoveryTally struct {
	listed, thinking, levelControl, budgetControl, summariesOnly, limited int
	notChat                                                               map[string][]string
}

func newDiscoveryTally() *discoveryTally {
	return &discoveryTally{notChat: map[string][]string{}}
}

func (t *discoveryTally) record(model seam.ProviderModel, profile chatProfile) {
	t.listed++
	if profile.unavailable != "" {
		code := strings.TrimPrefix(profile.unavailable, "gemini: ")
		if len(t.notChat[code]) < 16 {
			t.notChat[code] = append(t.notChat[code], model.ID)
		}
		return
	}
	if profile.note != "" {
		t.limited++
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
	codes := make([]string, 0, len(t.notChat))
	notChat := 0
	for code, ids := range t.notChat {
		codes = append(codes, code)
		notChat += len(ids)
	}
	sort.Strings(codes)
	log.InfoContext(ctx, "gemini model inventory read", "receipt", true, "request_id", requestID,
		"generate_content_models", t.listed, "not_chat_models", notChat, "not_chat_reasons", strings.Join(codes, ","),
		"limited_chat_models", t.limited, "thinking_models", t.thinking, "thinking_level_control", t.levelControl,
		"thinking_budget_control", t.budgetControl, "thinking_summaries_only", t.summariesOnly)
	if !log.Enabled(ctx, slog.LevelDebug) {
		return
	}
	for _, code := range codes {
		log.DebugContext(ctx, "gemini models excluded from chat", "reason", code, "model_ids", strings.Join(t.notChat[code], ","))
	}
}
