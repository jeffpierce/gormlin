package conversation

import (
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildDeliveryDescribesEarlierDispatchDecision(t *testing.T) {
	for _, outcome := range []seam.Outcome{seam.OutcomeFailed, seam.OutcomeHeld} {
		obs := childObservation(outcome, nil)
		obs.Source.Kind = childSourceAdmission
		if outcome == seam.OutcomeHeld {
			obs.Hold = &seam.Hold{HoldID: "hold", Reason: "model selection required"}
		} else {
			obs.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "route is unavailable"}
		}
		delivered, text := deliveredOf(t, obs)
		if !strings.Contains(delivered.Transcript.FinalTextNote, "earlier child dispatch") ||
			!strings.Contains(delivered.Transcript.FinalTextNote, "does not establish the child's later state") ||
			strings.Contains(delivered.Transcript.FinalTextNote, "child reported no assistant") {
			t.Fatalf("%s note=%q", outcome, delivered.Transcript.FinalTextNote)
		}
		if delivered.Source.Kind != childSourceAdmission || delivered.Outcome != outcome || delivered.Response != nil {
			t.Fatalf("decision changed during delivery: %+v", delivered)
		}
		if outcome == seam.OutcomeHeld && (delivered.Hold == nil || !strings.Contains(text, "model selection required")) {
			t.Fatal("original hold reason was lost")
		}
		if outcome == seam.OutcomeFailed && (delivered.Error == nil || !strings.Contains(text, "route is unavailable")) {
			t.Fatal("original refusal reason was lost")
		}
	}
}
