package ollama

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/readhttp"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Round 3 finding 4 and Dot pass 2 finding 1: one failed metadata GET is one
// cause, so it pages once. The readhttp attempt that exhausted its retries on
// a 503 fails; the metadata read keeps its own failed end and names that
// attempt's event, so the ring folds the two into one row.
func TestFailedMetadataGetWritesOneError(t *testing.T) {
	var logs bytes.Buffer
	log, ring := pagedDefault(t, &logs)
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
	var attempts int
	var meta, last map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		switch rec["unit_kind"] {
		case readhttp.UnitKindAttempt:
			attempts++
			last = rec
		case UnitKindMetadata:
			meta = rec
		}
	}
	if attempts == 0 || last["outcome"] != "failed" {
		t.Fatalf("%d read attempts, last = %v; want the exhausted 503 to fail:\n%s", attempts, last, logs.String())
	}
	if !sharesFailure(meta, last) || pages(ring) != 1 {
		t.Fatalf("metadata record = %v, %d pages; want failed naming event %v, one page:\n%s",
			meta, pages(ring), last["event_id"], logs.String())
	}
}
