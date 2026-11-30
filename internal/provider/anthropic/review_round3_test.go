package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// replyWithClaim answers 200 with an SSE body and a unified rate-limit claim.
func replyWithClaim(claim, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set(hdrClaim, claim)
		w.Header().Set(hdrFiveHUtil, "0.42")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(body))
	}
}

// Round 3 finding 1: the rate-limit header readout is routine detail. On a
// failed attempt it does not ride the ERROR event (main kept it at DEBUG); it
// stays on its own DEBUG line tied to the attempt by its unit id.
func TestAllowanceReadoutStaysOffTheFailureEvent(t *testing.T) {
	recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{},
		replyWithClaim("five_hour", errorFrameSSE("overloaded_error")))
	if len(recs) != 1 || recs[0]["level"] != "ERROR" {
		t.Fatalf("records = %d; want one failed attempt:\n%s", len(recs), logs)
	}
	fields, _ := recs[0]["fields"].(map[string]any)
	for key := range fields {
		if strings.HasPrefix(key, "allowance.") {
			t.Fatalf("failure event carries %s=%v", key, fields[key])
		}
	}
	found := false
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "anthropic: subscription allowance read" {
			found = rec["level"] == "DEBUG" && rec["unit_id"] == recs[0]["unit_id"] && rec["representative_claim"] == "five_hour"
		}
	}
	if !found {
		t.Fatalf("no DEBUG allowance line tied to unit %v:\n%s", recs[0]["unit_id"], logs)
	}
}

// Paid extra usage is operator-actionable and stays on the attempt's event.
func TestBilledOverageRidesTheAttemptEvent(t *testing.T) {
	recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{},
		replyWithClaim("overage", errorFrameSSE("overloaded_error")))
	if len(recs) != 1 || field(recs[0], "allowance.overage_billed") != true {
		t.Fatalf("overage not on the attempt event:\n%s", logs)
	}
}
