package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Older Ollama raw-only model_context_window records did not distinguish a
// plan from an exact runner observation. Keep their smaller planning bound,
// but never promote it to observed provenance or relabel the input count.
func TestMeasureBudgetsAgainstLegacyPlannedRequestWindow(t *testing.T) {
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "RT-OLLAMA-LOCAL-PROXY",
		RouteGeneration: 1, CredentialReference: "credential", CredentialGeneration: 1, ConfigurationRevision: 1,
		BillingLaneID: "lane", VendorModelID: "qwen3:1.7b", ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "inventory"}
	trained, used := int64(262144), int64(3000)
	stamp := time.Now().UTC()
	observation := &modeldiscovery.RouteObservation{ID: "inventory", CredentialGeneration: 1, FinishedAt: &stamp,
		Outcome: modeldiscovery.Success, Models: []seam.ProviderModel{{ID: choice.VendorModelID, InputTokenLimit: &trained}}}
	inventory := inventoryReader{snapshot: modeldiscovery.RouteSnapshot{Current: true, LatestAttempt: observation, LastSuccess: observation}}
	view := func(facts string) seam.UsageAttemptView {
		return seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: "attempt", ConversationID: "conversation",
			SelectedRouteModel: &seam.RouteModelCoordinate{RouteModelIntent: choice}}, FinishedAt: &stamp,
			LastObservation: &seam.UsageObservation{Source: "ollama.chat.usage", Scope: "request_cumulative", Complete: true, RawFacts: []byte(facts),
				Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: stamp}}
	}
	target := Target{ConversationID: "conversation", RouteModel: &choice}
	got := Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":4096}`)}, inventory, target)
	if got.Status != "observed" || got.WindowTokens == nil || *got.WindowTokens != 4096 ||
		got.WindowSource != seam.ContextWindowSourcePlannedRequest || got.Reason != "last_provider_request_planned_window" ||
		got.WindowEvidence == nil || got.WindowEvidence.PlannedTokens == nil || *got.WindowEvidence.PlannedTokens != 4096 ||
		got.WindowEvidence.ObservedTokens != nil || got.WindowObservedAt != nil ||
		got.WindowEvidence.ObservationReason != seam.ContextWindowEvidenceLegacyUnconfirmed {
		t.Fatalf("legacy request plan lost its unconfirmed provenance: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000}`)}, inventory, target)
	if got.Status != "observed" || got.WindowTokens == nil || *got.WindowTokens != trained ||
		got.WindowSource != seam.ContextWindowSourceRouteInventory {
		t.Fatalf("request without a reported window lost the inventory window: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":65536,"model_trained_context_window":131072,"model_context_window_memory_capped":1}`)}, inventory, target)
	if got.WindowTokens == nil || *got.WindowTokens != 65536 || got.WindowSource != seam.ContextWindowSourcePlannedRequest ||
		got.WindowSourceReason != ollamaMemoryCapReason || got.WindowModelLimitTokens == nil || *got.WindowModelLimitTokens != 131072 {
		t.Fatalf("memory-capped Ollama request lost its source reason: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":131072,"model_trained_context_window":131072,"model_memory_cap_known":0}`)}, inventory, target)
	if got.WindowSourceReason != "ollama_kv_cache_cap_unreported" || got.WindowModelLimitTokens == nil || *got.WindowModelLimitTokens != 131072 {
		t.Fatalf("unknown memory cap was hidden from the measured window: %+v", got)
	}
}
