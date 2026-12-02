package palace

// The index run event's other endings: stopped and interrupted runs end
// cancelled, a worker for a run another attempt already settled ends
// superseded, and a worker whose run cannot be read ends failed with the
// typed cause. Each is checked for outcome, level, effect and cause.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func openUnitStore(t *testing.T) (*Store, *unitLogBuffer) {
	t.Helper()
	logs := new(unitLogBuffer)
	store, err := Open(context.Background(), t.TempDir(), "main", slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, logs
}

// onlyRunEvent returns the one palace.index.run event for runID.
func onlyRunEvent(t *testing.T, logs *unitLogBuffer, runID string) map[string]any {
	t.Helper()
	var out []map[string]any
	for _, ev := range logs.unitEvents(t, indexRunUnitKind) {
		if unitGroup(ev, "fields")["run_id"] == runID {
			out = append(out, ev)
		}
	}
	if len(out) != 1 {
		t.Fatalf("palace.index.run events for %s = %d, want exactly 1:\n%v", runID, len(out), out)
	}
	return out[0]
}

func wantRunEnd(t *testing.T, ev map[string]any, outcome seam.UnitOutcome, effect seam.EffectState, level string) {
	t.Helper()
	if ev[seam.KeyOutcome] != string(outcome) || ev[seam.KeyEffectState] != string(effect) || ev["level"] != level {
		t.Fatalf("run ended %v/%v at %v, want %s/%s at %s\n%v", ev[seam.KeyOutcome], ev[seam.KeyEffectState], ev["level"], outcome, effect, level, ev)
	}
}

func blockedIndexFixture(t *testing.T, store *Store) <-chan struct{} {
	t.Helper()
	entered := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case r.URL.Path == "/api/tags":
			fmt.Fprintf(w, `{"models":[{"name":"test-embed:latest","digest":"sha256:%s"}]}`, strings.Repeat("a", 64))
		case r.URL.Path == "/api/embed" && strings.Contains(string(body), "body save-blocked"):
			entered <- struct{}{}
			<-r.Context().Done()
		case r.URL.Path == "/api/embed":
			fmt.Fprint(w, `{"model":"test-embed:latest","embeddings":[[0.2,0.4,0.6]]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: server.URL, Model: "test-embed:latest", TimeoutSeconds: 30})
	if _, err := store.MutateMemory(writerCtx(primeAgent), saveMutation("save-blocked")); err != nil {
		t.Fatal(err)
	}
	return entered
}

// startBlockedRun starts a one-record run whose record embed blocks until
// the worker's context ends, and returns once the worker is inside it.
func startBlockedRun(t *testing.T, hostCtx context.Context, store *Store) (*IndexService, string) {
	t.Helper()
	entered := blockedIndexFixture(t, store)
	owner := newIndexService(hostCtx, store)
	t.Cleanup(func() { _ = owner.Close() })
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "idx-blocked", Database: "main", Mode: "all"})
	if err != nil || started.Total != 1 {
		t.Fatalf("start = %+v, %v", started, err)
	}
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the worker never reached the record's embed")
	}
	return owner, started.RunID
}

func TestIndexRunStoppedEndsCancelled(t *testing.T) {
	for _, tc := range []struct {
		name, actor, via string
		ctx              context.Context
	}{
		{"operator", seam.CancelActorOperator, "palace.index.control", seam.WithCancelActor(writerCtx(primeAgent), seam.CancelActorOperator, "palace.index.control")},
		{"agent", primeAgent.Principal, "agent_tool_call", writerCtx(primeAgent)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, logs := openUnitStore(t)
			owner, runID := startBlockedRun(t, context.Background(), store)
			if _, err := owner.ControlIndex(tc.ctx, seam.PalaceIndexControl{CommandID: "stop-blocked", Database: "main", RunID: runID, Action: "stop"}); err != nil {
				t.Fatal(err)
			}
			if settled := waitIndexRunSettled(t, owner, runID); settled.State != seam.PalaceIndexState(indexStateStopped) {
				t.Fatalf("run settled as %s, want stopped", settled.State)
			}
			_ = owner.Close()
			wantIndexRunCancellation(t, onlyRunEvent(t, logs, runID), indexStateStopped, tc.actor, tc.via)
		})
	}
}

type indexChangeCallback func(seam.StateTopic, string)

func (f indexChangeCallback) Changed(topic seam.StateTopic, scope string, _ int64) {
	f(topic, scope)
}

func TestIndexRunStoppedBeforeLaunchKeepsFirstRequester(t *testing.T) {
	store, logs := openUnitStore(t)
	blockedIndexFixture(t, store)
	owner := newIndexService(context.Background(), store)
	defer owner.Close()
	var changes atomic.Int32
	owner.SetStateChangeSink(indexChangeCallback(func(topic seam.StateTopic, database string) {
		if topic != seam.StateTopicPalaceIndex || changes.Add(1) != 2 {
			return
		}
		// The first push announced preparation. This push is synchronous
		// after queued is saved and before StartIndex launches its worker.
		agent := writerCtx(primeAgent)
		run, err := owner.ControlIndex(agent, seam.PalaceIndexControl{
			CommandID: "first-stop", Database: database, Action: "stop",
		})
		if err != nil || run.State != indexStateStopping {
			t.Errorf("first Stop = %+v, %v; want stopping", run, err)
			return
		}
		operator := seam.WithCancelActor(agent, seam.CancelActorOperator, "palace.index.control")
		if _, err := owner.ControlIndex(operator, seam.PalaceIndexControl{
			CommandID: "repeat-stop", Database: database, RunID: run.RunID, Action: "stop",
		}); err != nil {
			t.Errorf("repeat Stop: %v", err)
		}
	}))
	started, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{
		CommandID: "queued-before-stop", Database: "main", Mode: "all",
	})
	if err != nil || started.Total != 1 {
		t.Fatalf("start = %+v, %v", started, err)
	}
	waitIndexRunSettled(t, owner, started.RunID)
	_ = owner.Close()
	ev := onlyRunEvent(t, logs, started.RunID)
	wantIndexRunCancellation(t, ev, indexStateStopped, primeAgent.Principal, "agent_tool_call")
	if unitGroup(ev, "counts")["records_attempted"] != nil || unitGroup(ev, "fields")["run_pending"] != float64(1) {
		t.Fatalf("queued Stop attempted a record: %v", ev)
	}
}

func TestIndexRunInterruptedByShutdownEndsCancelled(t *testing.T) {
	for _, parentFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("parent_first=%t", parentFirst), func(t *testing.T) {
			store, logs := openUnitStore(t)
			hostCtx, stopHost := context.WithCancel(context.Background())
			defer stopHost()
			owner, runID := startBlockedRun(t, hostCtx, store)
			if parentFirst {
				stopHost()
				// Prove the worker has already settled before Close can
				// supply the typed service cancellation.
				if run := waitIndexRunSettled(t, owner, runID); run.State != indexStateInterrupted {
					t.Fatalf("run settled as %s, want interrupted", run.State)
				}
			}
			_ = owner.Close()
			ev := onlyRunEvent(t, logs, runID)
			wantRunEnd(t, ev, seam.UnitOutcomeCancelled, seam.EffectCommitted, "DEBUG")
			fields, cause := unitGroup(ev, "fields"), unitGroup(ev, "cause")
			if fields["run_state"] != indexStateInterrupted || fields["cancel_requested"] != nil ||
				fields["cancel_requested_by"] != nil || fields["cancel_via"] != nil ||
				cause["type"] != seam.HostShutdownCauseType || cause["code"] != string(seam.CodeCancelled) {
				t.Fatalf("run event = %v, want interrupted by host shutdown with no cancel request", ev)
			}
		})
	}
}

func wantIndexRunCancellation(t *testing.T, ev map[string]any, state, actor, via string) {
	t.Helper()
	wantRunEnd(t, ev, seam.UnitOutcomeCancelled, seam.EffectCommitted, "INFO")
	fields := unitGroup(ev, "fields")
	if fields["run_state"] != state || fields["cancel_requested"] != true ||
		fields["cancel_requested_by"] != actor || fields["cancel_via"] != via ||
		unitGroup(ev, "cause")["type"] != "cancel_requested" || fields["context_cause"] != nil {
		t.Fatalf("run event = %v, want %s requested by %s via %s", ev, state, actor, via)
	}
}

// runWorkerNow runs one worker attempt on the calling goroutine, the way
// launch would, so a test can hand it a run in any saved state.
func runWorkerNow(owner *IndexService, runID string, attempt int) {
	owner.wg.Add(1)
	owner.runWorker(context.Background(), "main", runID, &indexWorkerHandle{runID: runID, attempt: attempt, cancel: func(error) {}})
}

func TestIndexRunWorkerForSettledRunEndsSuperseded(t *testing.T) {
	store, logs := openUnitStore(t)
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("main")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns["done"] = indexRun{RunID: "done", CommandID: "start-done", Database: "main", Archive: "active", Mode: "missing",
		State: indexStateStopped, Sequence: 1, Attempt: 2, Revision: 1, CreatedAt: indexNow(), Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	store.engines["main"] = candidate
	err = store.saveSnapshotLocked("main")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	owner := NewIndexService(context.Background(), store)
	t.Cleanup(func() { _ = owner.Close() })

	runWorkerNow(owner, "done", 1) // a stale attempt 1 of a run attempt 2 already stopped
	ev := onlyRunEvent(t, logs, "done")
	wantRunEnd(t, ev, seam.UnitOutcomeSuperseded, seam.EffectNone, "INFO")
	if unitGroup(ev, "fields")["stage"] != "settlement_skipped" || ev["cause"] != nil {
		t.Fatalf("superseded run event = %v, want stage settlement_skipped and no cause", ev)
	}
}

func TestIndexRunWorkerForMissingRunEndsFailedWithCause(t *testing.T) {
	store, logs := openUnitStore(t)
	owner := NewIndexService(context.Background(), store)
	t.Cleanup(func() { _ = owner.Close() })

	runWorkerNow(owner, "missing", 1)
	ev := onlyRunEvent(t, logs, "missing")
	wantRunEnd(t, ev, seam.UnitOutcomeFailed, seam.EffectUnknown, "ERROR")
	cause := unitGroup(ev, "cause")
	if cause["type"] != "run_unavailable" || cause["phase"] != string(seam.PhaseReconciliation) || cause["source"] != "internal/palace" || cause["detail"] != "index run unavailable" {
		t.Fatalf("failed run cause = %v, want the run_unavailable cause with the error's own text", cause)
	}
	if unitGroup(ev, "fields")["stage"] != "startup_failed" {
		t.Fatalf("failed run fields = %v, want stage startup_failed", unitGroup(ev, "fields"))
	}
}
