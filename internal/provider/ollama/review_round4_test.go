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

	"github.com/jeffpierce/gormlin/internal/diag"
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

// pagedDefault writes every record as JSON to logs and to a Recent problems
// ring, and makes that logger the default for the test (readhttp's attempt
// units write through the default logger).
func pagedDefault(t *testing.T, logs *bytes.Buffer) (*slog.Logger, *diag.Ring) {
	t.Helper()
	ring := diag.NewRing()
	h := diag.New(diag.NewRingHandler(ring), slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelDebug)
	log := slog.New(h)
	previous := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(previous) })
	return log, ring
}

// pages is the number of rows in the Recent problems ring.
func pages(ring *diag.Ring) int {
	rows, _, _, _, _ := ring.Snapshot(0, 100)
	return len(rows)
}

// sharesFailure reports whether the metadata record keeps a failed end and
// names the read attempt's event as the cause it shares (Dot pass 2 finding 1).
func sharesFailure(meta, attempt map[string]any) bool {
	return meta["outcome"] == "failed" && meta["level"] == "ERROR" && meta["cause_event_id"] != nil &&
		meta["cause_event_id"] == attempt["event_id"]
}

// Dot pass 1 finding 1 and pass 2 finding 1: a GET whose body breaks mid-read
// is one cause. The readhttp attempt holds that body and records the broken
// read; the metadata read keeps its own failed end and names that event, so
// both reach every sink and the operator is paged once.
func TestBrokenMetadataBodyWritesOneError(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedDefault(t, &logs)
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
	var meta, attempt map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["unit_kind"] {
		case readhttp.UnitKindAttempt:
			attempt = rec
		case UnitKindMetadata:
			meta = rec
		}
	}
	if attemptCause, _ := attempt["cause"].(map[string]any); attemptCause["type"] != "body_read_failed" {
		t.Fatalf("attempt cause = %v; want the broken read:\n%s", attemptCause, logs.String())
	}
	if !sharesFailure(meta, attempt) || pages(ring) != 1 {
		t.Fatalf("metadata record = %v, %d pages; want failed naming event %v, one page:\n%s",
			meta, pages(ring), attempt["event_id"], logs.String())
	}
}

// Dot pass 2 finding 1: a final 429 is an ordinary refusal. The read attempt
// and the metadata read both stay refused, nothing is named and nothing pages.
func TestFinalRateLimitStaysARefusal(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedDefault(t, &logs)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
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
		t.Fatal("a 429 metadata read returned no error")
	}
	var meta, last map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["unit_kind"] {
		case readhttp.UnitKindAttempt:
			last = rec
		case UnitKindMetadata:
			meta = rec
		}
	}
	if last["outcome"] != "refused" || meta["outcome"] != "refused" || meta["cause_event_id"] != nil || pages(ring) != 0 {
		t.Fatalf("attempt = %v, metadata = %v, %d pages; want two refusals, nothing paged:\n%s",
			last["outcome"], meta, pages(ring), logs.String())
	}
}
