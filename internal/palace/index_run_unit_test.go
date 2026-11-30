package palace

// The index worker's one terminal unit event: a run that completes and a run
// that completes with a failed record each end in exactly one palace.index.run
// event, written after the run's last state is persisted, under the unit of
// the command that started it, and the per-record receipt lines it replaces
// are gone.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// unitLogBuffer is a goroutine-safe log sink; the worker writes from its own
// goroutine.
type unitLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *unitLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// records returns every JSON log line, decoded.
func (b *unitLogBuffer) records(t *testing.T) []map[string]any {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(b.buf.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("log line is not JSON: %v\n%s", err, line)
		}
		out = append(out, rec)
	}
	return out
}

// unitEvents returns the unit events of kind.
func (b *unitLogBuffer) unitEvents(t *testing.T, kind string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, rec := range b.records(t) {
		if rec["msg"] == diag.UnitEventMessage && rec[seam.KeyUnitKind] == kind {
			out = append(out, rec)
		}
	}
	return out
}

func unitGroup(rec map[string]any, name string) map[string]any {
	g, _ := rec[name].(map[string]any)
	return g
}

func TestIndexRunEndsInOneUnitEvent(t *testing.T) {
	cases := []struct {
		name, embedStatus string
		wantOutcome       seam.UnitOutcome
		wantLevel         string
		wantCount         string
	}{
		{name: "completed", embedStatus: "ok", wantOutcome: seam.UnitOutcomeCompleted, wantLevel: "INFO", wantCount: "records_succeeded"},
		{name: "partial", embedStatus: "fail", wantOutcome: seam.UnitOutcomePartial, wantLevel: "ERROR", wantCount: "records_failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			logs := new(unitLogBuffer)
			store, err := Open(ctx, t.TempDir(), "main", slog.New(slog.NewJSONHandler(logs, nil)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Only the record's own embed fails; a start's profile probe, if
				// it sends one, does not carry the record's content.
				body, _ := io.ReadAll(r.Body)
				record := strings.Contains(string(body), "body save-unit")
				switch {
				case r.URL.Path == "/api/tags":
					fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
				case r.URL.Path == "/api/embed" && (tc.embedStatus == "ok" || !record):
					fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.2,0.4,0.6]]}`)
				case r.URL.Path == "/api/embed":
					http.Error(w, `{"error":"model failed to load"}`, http.StatusBadRequest)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 10})
			if _, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("save-unit")); err != nil {
				t.Fatal(err)
			}
			owner := NewIndexService(ctx, store)
			t.Cleanup(func() { _ = owner.Close() })

			parentCtx, parent := diag.StartUnit(writerCtx(primeAgent), nil, diag.UnitSpec{Kind: "test.start", Module: seam.ModulePalace, OperationID: "op-start"})
			started, err := owner.StartIndex(parentCtx, seam.PalaceIndexStart{CommandID: "idx-unit", Database: "main", Mode: "all"})
			if err != nil || started.Total != 1 {
				t.Fatalf("start = %+v, %v", started, err)
			}
			settled := waitIndexRunSettled(t, owner, started.RunID)
			_ = owner.Close() // waits for the worker, so its End has run
			if tc.wantOutcome == seam.UnitOutcomeCompleted && settled.Succeeded != 1 {
				t.Fatalf("run settled as %+v, want its record embedded", settled)
			}

			events := logs.unitEvents(t, indexRunUnitKind)
			if len(events) != 1 {
				t.Fatalf("palace.index.run events = %d, want exactly 1:\n%v", len(events), events)
			}
			ev := events[0]
			fields, counts := unitGroup(ev, "fields"), unitGroup(ev, "counts")
			for key, want := range map[string]any{
				seam.KeyOutcome: string(tc.wantOutcome), seam.KeyEffectState: string(seam.EffectCommitted),
				"level": tc.wantLevel, seam.KeyTraceID: parent.TraceID(), seam.KeyParentUnitID: parent.UnitID(),
				seam.KeyOperationID: "op-start",
			} {
				if ev[key] != want {
					t.Fatalf("%s = %v, want %v\n%v", key, ev[key], want, ev)
				}
			}
			if fields["run_id"] != started.RunID || fields["run_state"] != string(settled.State) {
				t.Fatalf("fields = %v, want run %s settled %s", fields, started.RunID, settled.State)
			}
			if counts[tc.wantCount] != float64(1) || counts["records_attempted"] != float64(1) {
				t.Fatalf("counts = %v, want %s=1 and records_attempted=1", counts, tc.wantCount)
			}
			if cause := unitGroup(ev, "cause"); tc.wantOutcome == seam.UnitOutcomePartial && (cause["code"] != string(seam.CodeRouteUnavailable) || fields["last_record_failure_memory_id"] == nil) {
				t.Fatalf("a failed record left no typed cause on the run event: cause=%v fields=%v", cause, fields)
			}
			for _, rec := range logs.records(t) {
				if action := rec["action"]; action == "index_record" || action == "index_settle" {
					t.Fatalf("a per-record or settle receipt line the run event replaces is still written: %v", rec)
				}
			}
		})
	}
}
