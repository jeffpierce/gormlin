package codex

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAppServerModelContextWindowSharesLastTurnUsageObservation(t *testing.T) {
	raw := json.RawMessage(`{"threadId":"thread-a","turnId":"turn-b","tokenUsage":{"total":{"inputTokens":8900,"cachedInputTokens":200,"outputTokens":400,"reasoningOutputTokens":50,"totalTokens":9300},"last":{"inputTokens":8100,"cachedInputTokens":200,"outputTokens":100,"reasoningOutputTokens":20,"totalTokens":8200},"modelContextWindow":1000000}}`)
	normalized, ok := NormalizeTokenUsage(raw)
	if !ok {
		t.Fatal("app-server token usage was not normalized")
	}
	var p tokenUsageParams
	if err := json.Unmarshal(normalized, &p); err != nil {
		t.Fatal(err)
	}
	if p.Info.ModelContextWindow == nil || *p.Info.ModelContextWindow != 1000000 {
		t.Fatalf("window was dropped: %+v", p.Info)
	}
	session := &seam.ProviderSession{ProviderSessionID: p.ThreadID, ProviderTurnID: p.TurnID}
	observed := usageObservation(p.Info, session, p.ObservedMethod, "usage_update", time.Now())
	var facts struct {
		Window int64 `json:"model_context_window"`
	}
	if err := json.Unmarshal(observed.RawFacts, &facts); err != nil {
		t.Fatal(err)
	}
	if observed.Source != "codex.app-server.thread/tokenUsage/updated" ||
		observed.Scope != "thread_cumulative" || !observed.Complete ||
		observed.Last == nil || observed.Last.InputTokens == nil || *observed.Last.InputTokens != 8100 ||
		facts.Window != 1000000 || observed.ProviderSession.ProviderTurnID != "turn-b" {
		t.Fatalf("window and numerator lost their shared turn: %+v", observed)
	}
}
