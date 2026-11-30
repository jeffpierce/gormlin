package credentialsource

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// relayRecords runs one relay metadata read through a JSON default logger and
// returns the records it wrote, by unit_kind.
func relayRecords(t *testing.T, method, path string, status int, body string) map[string][]map[string]any {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	var target map[string]any
	var payload []byte
	if method == http.MethodPost {
		payload = []byte("{}")
	}
	_ = relayMetadata(context.Background(), server.Client(), server.URL, method, path, payload, &target)
	out := map[string][]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "unit.end" {
			kind, _ := rec["unit_kind"].(string)
			out[kind] = append(out[kind], rec)
		}
	}
	if len(out[UnitKindRelayMetadata]) != 1 {
		t.Fatalf("relay metadata records = %d, want 1:\n%s", len(out[UnitKindRelayMetadata]), logs.String())
	}
	return out
}

// Finding 3: the relay's POST /api/me and GET /api/status are each one read
// settled after status, read and decode; the account id is never recorded.
func TestRelayMetadataIsSettledAfterDecode(t *testing.T) {
	cases := []struct {
		name, method, path string
		status             int
		body, outcome      string
		causeType          string
	}{
		{"me answered", http.MethodPost, "/api/me", 200, `{"id":"synthetic-account-77"}`, "completed", ""},
		{"me 401", http.MethodPost, "/api/me", 401, `{"error":"signed out"}`, "refused", "metadata_status_rejected"},
		{"me bad json", http.MethodPost, "/api/me", 200, `{"id":`, "failed", "invalid_json"},
		// A GET's 4xx is its wire attempt's refusal (readhttp); the read names it.
		{"status 401", http.MethodGet, "/api/status", 401, `{}`, "completed", "metadata_status_rejected"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recs := relayRecords(t, tc.method, tc.path, tc.status, tc.body)
			rec := recs[UnitKindRelayMetadata][0]
			if raw, _ := json.Marshal(recs); strings.Contains(string(raw), "synthetic-account-77") {
				t.Fatalf("a record kept the account id: %s", raw)
			}
			cause, _ := rec["cause"].(map[string]any)
			if rec["outcome"] != tc.outcome || (tc.causeType != "" && cause["type"] != tc.causeType) {
				t.Fatalf("outcome=%v cause=%v; want %s/%s", rec["outcome"], cause, tc.outcome, tc.causeType)
			}
			if tc.method == http.MethodGet && len(recs["provider.read.attempt"]) != 1 {
				t.Fatalf("GET wire attempts = %d, want 1", len(recs["provider.read.attempt"]))
			}
		})
	}
}
