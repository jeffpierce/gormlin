package ollama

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

	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Round 3 finding 4: one failed metadata GET is one cause, so it writes one
// ERROR. The readhttp attempt that exhausted its retries on a 503 is the
// failure of record; the metadata read keeps the cause at INFO and names it.
func TestFailedMetadataGetWritesOneError(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(log) // readhttp's attempt units write through the default logger
	defer slog.SetDefault(previous)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":"busy"}`)
	}))
	defer server.Close()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: localRoute,
		RouteGeneration: 1, VendorModelID: "model:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, log)
	if err != nil {
		t.Fatal(err)
	}
	var target map[string]any
	if _, err := adapter.metadata(context.Background(), http.MethodGet, "/api/tags", nil, localTestCredential{}, &target); err == nil {
		t.Fatal("a 503 metadata read returned no error")
	}
	var errors, attempts int
	var meta map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["level"] == "ERROR" {
			errors++
		}
		switch rec["unit_kind"] {
		case readhttp.UnitKindAttempt:
			attempts++
		case UnitKindMetadata:
			meta = rec
		}
	}
	if errors != 1 || attempts == 0 {
		t.Fatalf("ERROR records = %d over %d read attempts, want exactly 1:\n%s", errors, attempts, logs.String())
	}
	fields, _ := meta["fields"].(map[string]any)
	cause, _ := meta["cause"].(map[string]any)
	if meta["level"] != "INFO" || fields["outcome_of_record"] != "read_attempt" || cause["type"] != "http_rejected" {
		t.Fatalf("metadata record = %v at %v fields=%v cause=%v", meta["outcome"], meta["level"], fields, cause)
	}
}
