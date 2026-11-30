package credentialsource

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Re-review (medium): a relay read answered 503 is a failed read whose event
// and returned error both keep the status; the observation reason is still
// metadata_status_rejected for every caller.
func TestRelayStatusIsKeptOnEventAndError(t *testing.T) {
	recs := relayRecords(t, http.MethodPost, "/api/me", http.StatusServiceUnavailable, `{}`)
	rec := recs[UnitKindRelayMetadata][0]
	cause, _ := rec["cause"].(map[string]any)
	chain, _ := json.Marshal(cause["chain"])
	if rec["outcome"] != "failed" || !strings.Contains(string(chain), "http_status=503") {
		t.Fatalf("503 relay read = %v chain=%s; want failed with the status", rec["outcome"], chain)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	var target map[string]any
	err := relayMetadata(context.Background(), server.Client(), server.URL, http.MethodPost, "/api/me", []byte("{}"), &target)
	if relayObservationReason(err) != "metadata_status_rejected" || !strings.Contains(err.Error(), "HTTP 503") {
		t.Fatalf("returned error = %v (reason %q); want the reason and the status", err, relayObservationReason(err))
	}
}
