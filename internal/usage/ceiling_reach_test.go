package usage

import (
	"testing"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reaching a ceiling stops new work on billed lanes. Two mistakes here cost
// money: a cloud lane (Ollama's cloud is billed per token) treated as local,
// so its elapsed-time ceiling never stops it; or a running turn treated as new
// work and stopped half-done.
func TestCeilingReachWarnsOnlyLocallyAndLetsRunningWorkFinish(t *testing.T) {
	routes, err := catalog.RouteTypes()
	if err != nil {
		t.Fatal(err)
	}
	warned := map[string]bool{}
	for _, route := range routes {
		if seam.TimeLimitWarnsOnly(seam.RequestLimitScope{IntendedClass: route.IntendedBillingLane}) {
			warned[route.RouteTypeID] = true
		}
	}
	if len(warned) != 1 || !warned["RT-OLLAMA-LOCAL-PROXY"] {
		t.Fatalf("only the local Ollama route may warn instead of stopping; warn-only routes: %v", warned)
	}

	b := newBook()
	put := func(attempt, operation seam.OpaqueID, outcome string) {
		b.put(attemptState{view: seam.UsageAttemptView{Attribution: seam.UsageAttribution{AttemptID: attempt, OperationID: operation}, Outcome: outcome}})
	}
	put("a1", "turn", "held")
	if b.operationAdmitted("turn") {
		t.Fatal("a turn whose only request was held has not started, so a ceiling must still stop it")
	}
	put("a2", "turn", "completed")
	if !b.operationAdmitted("turn") {
		t.Fatal("a turn with an admitted request is running; its follow-ups must finish")
	}
	if b.operationAdmitted("other-turn") || b.operationAdmitted("") {
		t.Fatal("another or unnamed operation is not running")
	}
}
