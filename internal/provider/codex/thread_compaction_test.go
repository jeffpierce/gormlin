package codex

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Codex thread compacted only at its own default (90% of the full window)
// while the usable budget was 184,560 of a 258,400 window, so requests of
// 185,164 to 222,663 input tokens went out. The thread must carry the host's
// threshold, also when the turn has no host tool endpoint.
func TestThreadCarriesHostCompactionThreshold(t *testing.T) {
	budget := contextbudget.DefaultPolicy.ForWindow(258_400, 32_000)
	at, ok := contextbudget.DefaultPolicy.AutoSummarizeFrom(budget)
	if !ok || budget.UsableTokens != 184_560 || at != 184_561 {
		t.Fatalf("budget=%+v threshold=%d", budget, at)
	}
	transport := &effectiveContinuationTransport{started: json.RawMessage(`{"thread":{"id":"fresh-thread","turns":[]}}`)}
	req := seam.DispatchRequest{PermissionTier: testFullTier, Binding: seam.BindingCoordinate{VendorModelID: "model"},
		Continuation: &seam.ContinuationControl{Decision: seam.ContinuationDecision{Mode: seam.ContinuationEmpty}},
		ContextBudget: &seam.DispatchContextBudget{WindowTokens: budget.InputWindowTokens, UsableTokens: budget.UsableTokens,
			WindowSource: seam.ContextWindowSourceNativeProvider, AutoCompactTokens: at}}
	hostMCP := &hostMCPOperation{log: hostTestLogger(), compaction: threadCompactionFor(req.ContextBudget)}
	defer hostMCP.release()
	if _, failure, err := New("binding", transport, hostTestLogger()).prepareSession(context.Background(), req, hostMCP); err != nil || failure != nil {
		t.Fatalf("failure=%v err=%v", failure, err)
	}
	params, _ := transport.params[len(transport.params)-1].(map[string]any)
	config, _ := params["config"].(map[string]any)
	if transport.methods[len(transport.methods)-1] != methodThreadStart || config[codexAutoCompactKey] != at {
		t.Fatalf("thread/start config=%#v", params["config"])
	}
}
