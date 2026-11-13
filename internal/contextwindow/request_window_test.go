package contextwindow

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Ollama adapter reports the runtime context a request ran with as the
// usage fact model_context_window. The meter must budget against it, not the
// inventory's trained maximum (an audit found 3,000 tokens read as 1% of
// 262,144 while the daemon ran 4,096 and was 73% full).
func TestMeasureBudgetsAgainstRequestReportedWindow(t *testing.T) {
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
			LastObservation: &seam.UsageObservation{Scope: "request_cumulative", Complete: true, RawFacts: []byte(facts),
				Counters: seam.UsageCounters{InputTokens: &used}, ObservedAt: stamp}}
	}
	target := Target{ConversationID: "conversation", RouteModel: &choice}
	got := Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":4096}`)}, inventory, target)
	if got.Status != "observed" || got.WindowTokens == nil || *got.WindowTokens != 4096 ||
		got.WindowSource != seam.ContextWindowSourceNativeProvider || got.Reason != "last_provider_request_reported_window" {
		t.Fatalf("reported request window not used: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000}`)}, inventory, target)
	if got.Status != "observed" || got.WindowTokens == nil || *got.WindowTokens != trained ||
		got.WindowSource != seam.ContextWindowSourceRouteInventory {
		t.Fatalf("request without a reported window lost the inventory window: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":65536,"model_trained_context_window":131072,"model_context_window_memory_capped":1}`)}, inventory, target)
	if got.WindowTokens == nil || *got.WindowTokens != 65536 || got.WindowSource != seam.ContextWindowSourceNativeProvider ||
		got.WindowSourceReason != ollamaMemoryCapReason || got.WindowModelLimitTokens == nil || *got.WindowModelLimitTokens != 131072 {
		t.Fatalf("memory-capped Ollama request lost its source reason: %+v", got)
	}
	got = Measure(context.Background(), attemptReader{view(`{"prompt_eval_count":3000,"model_context_window":131072,"model_trained_context_window":131072,"model_memory_cap_known":0}`)}, inventory, target)
	if got.WindowSourceReason != "ollama_kv_cache_cap_unreported" || got.WindowModelLimitTokens == nil || *got.WindowModelLimitTokens != 131072 {
		t.Fatalf("unknown memory cap was hidden from the measured window: %+v", got)
	}
}
