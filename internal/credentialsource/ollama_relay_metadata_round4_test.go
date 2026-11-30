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

// relayAlerts runs one relay GET against handler and returns the records at
// WARN or above and the relay read's own record.
func relayAlerts(t *testing.T, handler http.HandlerFunc) (alerts []map[string]any, relay map[string]any) {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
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
		if rec["level"] == "WARN" || rec["level"] == "ERROR" {
			alerts = append(alerts, rec)
		}
		if rec["unit_kind"] == UnitKindRelayMetadata {
			relay = rec
		}
	}
	return alerts, relay
}

// Dot pass 1 finding 1: a relay GET that fails on the wire (a 5xx after its
// retries, or a body that breaks mid-read) is one cause with one alert, the
// readhttp attempt's. The relay read keeps its cause and names that event.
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
			alerts, relay := relayAlerts(t, handler)
			if len(alerts) != 1 || alerts[0]["unit_kind"] != "provider.read.attempt" {
				t.Fatalf("alerts = %v; want the one read attempt", alerts)
			}
			fields, _ := relay["fields"].(map[string]any)
			if relay["level"] != "INFO" || fields["outcome_of_record"] != "read_attempt" || relay["cause"] == nil {
				t.Fatalf("relay record = %v at %v fields=%v cause=%v", relay["outcome"], relay["level"], fields, relay["cause"])
			}
		})
	}
}
