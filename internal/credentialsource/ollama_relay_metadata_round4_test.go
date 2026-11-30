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

	"github.com/jeffpierce/gormlin/internal/diag"
)

// relayAlerts runs one relay GET against handler and returns the Recent
// problems rows, the last readhttp attempt's record and the relay read's own.
func relayAlerts(t *testing.T, handler http.HandlerFunc) (rows []diag.Entry, attempt, relay map[string]any) {
	t.Helper()
	var logs bytes.Buffer
	ring := diag.NewRing()
	h := diag.New(diag.NewRingHandler(ring), slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelDebug)
	previous := slog.Default()
	slog.SetDefault(slog.New(h))
	defer slog.SetDefault(previous)
	server := httptest.NewServer(handler)
	defer server.Close()
	var target map[string]any
	if err := relayMetadata(context.Background(), server.Client(), server.URL, http.MethodGet, "/api/status", nil, &target); err == nil {
		t.Fatal("a failed relay read returned no error")
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil || rec["msg"] != "unit.end" {
			continue
		}
		switch rec["unit_kind"] {
		case "provider.read.attempt":
			attempt = rec
		case UnitKindRelayMetadata:
			relay = rec
		}
	}
	rows, _, _, _, _ = ring.Snapshot(0, 100)
	return rows, attempt, relay
}

// Dot pass 1 finding 1 and pass 2 finding 1: a relay GET that fails on the
// wire (a 5xx after its retries, or a body that breaks mid-read) is one cause
// that pages once. The readhttp attempt fails; the relay read keeps its own
// failed end and names that attempt's event, so the ring holds one row.
func TestRelayGetFailurePagesOnce(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"503": func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{}`)
		},
		"broken body": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "200")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":`)
			w.(http.Flusher).Flush()
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				_ = conn.Close()
			}
		},
	}
	for name, handler := range cases {
		t.Run(name, func(t *testing.T) {
			rows, attempt, relay := relayAlerts(t, handler)
			if relay["outcome"] != "failed" || relay["level"] != "ERROR" || relay["cause_event_id"] == nil ||
				relay["cause_event_id"] != attempt["event_id"] {
				t.Fatalf("relay record = %v; want failed naming the read attempt's event %v", relay, attempt["event_id"])
			}
			if len(rows) != 1 || rows[0].Attrs["event_id"] != attempt["event_id"] {
				t.Fatalf("Recent problems = %+v; want the one read attempt row", rows)
			}
		})
	}
}
