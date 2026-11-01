package goals

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestContinuationProjectionDistinguishesEmptyFromUnavailableBudgets(t *testing.T) {
	decision := seam.GoalContinuationDecision{}
	projectMissingContinuationBudgets(&decision, nil)
	decision.BudgetObservations = cloneBudgetObservations(decision.BudgetObservations)
	blob, err := json.Marshal(decision)
	if err != nil {
		t.Fatal(err)
	}
	if decision.BudgetObservations == nil || decision.Target.SuccessorLinks == nil || !bytes.Contains(blob, []byte(`"budget_observations":[]`)) {
		t.Fatalf("known-empty budget selection projected incorrectly: %s", blob)
	}

	projectMissingContinuationBudgets(&decision, []seam.GoalBudget{{BudgetID: "budget-1", Kind: seam.GoalBudgetTokens, Limit: "10", Unit: "tokens"}})
	decision.BudgetObservations = cloneBudgetObservations(decision.BudgetObservations)
	if len(decision.BudgetObservations) != 1 || decision.BudgetObservations[0].State != "unavailable" || decision.BudgetObservations[0].ObservedValue != nil {
		t.Fatalf("missing historical evidence was presented as measured: %+v", decision.BudgetObservations)
	}
}
