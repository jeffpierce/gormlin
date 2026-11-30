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

// brokenBody answers 200 with a Content-Length it never delivers: the client's
// read fails partway, as when a connection drops mid-answer.
func brokenBody(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Length", "200")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"models":[`)
	w.(http.Flusher).Flush()
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// Dot pass 1 finding 1: a GET whose body breaks mid-read is one cause. The
// readhttp attempt holds that body and records the broken read (its one
// ERROR); the metadata read keeps its own cause at INFO and names it.
func TestBrokenMetadataBodyWritesOneError(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(log) // readhttp's attempt units write through the default logger
	defer slog.SetDefault(previous)
	server := httptest.NewServer(http.HandlerFunc(brokenBody))
	defer server.Close()
	binding := seam.BindingCoordinate{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: localRoute,
		RouteGeneration: 1, VendorModelID: "model:latest", ExecutionMode: seam.ExecutionModeOrdinary}
	adapter, err := NewAdapter(binding, server.URL, server.Client(), nil, log)
	if err != nil {
		t.Fatal(err)
	}
	var target map[string]any
	if _, err := adapter.metadata(context.Background(), http.MethodGet, "/api/tags", nil, localTestCredential{}, &target); err == nil {
		t.Fatal("a broken metadata body returned no error")
	}
	var errors int
	var meta, attempt map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["level"] == "ERROR" || rec["level"] == "WARN" {
			errors++
		}
		switch rec["unit_kind"] {
		case readhttp.UnitKindAttempt:
			attempt = rec
		case UnitKindMetadata:
			meta = rec
		}
	}
	if attemptCause, _ := attempt["cause"].(map[string]any); errors != 1 || attemptCause["type"] != "body_read_failed" {
		t.Fatalf("alerts = %d, attempt cause = %v; want the one ERROR on the read attempt:\n%s", errors, attemptCause, logs.String())
	}
	fields, _ := meta["fields"].(map[string]any)
	cause, _ := meta["cause"].(map[string]any)
	if meta["level"] != "INFO" || fields["outcome_of_record"] != "read_attempt" || cause["type"] != "metadata_read_failed" {
		t.Fatalf("metadata record = %v at %v fields=%v cause=%v", meta["outcome"], meta["level"], fields, cause)
	}
}
