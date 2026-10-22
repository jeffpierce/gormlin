package computeruse

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

type activateRecoveryBackend struct {
	mu          sync.Mutex
	inspections int
	mutations   int
	activations int
}

func (b *activateRecoveryBackend) Execute(_ context.Context, req Request) (Response, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch req.Action {
	case "inspect":
		b.inspections++
		return Response{OK: true, Window: &Window{ID: "window-1", Title: "Fixture", Bounds: Rect{Width: 640, Height: 480}}, Elements: []Element{{ID: "element-1", Role: "edit", Enabled: true}}}, nil
	case "set_value":
		b.mutations++
		return Response{OK: true}, nil
	case "activate":
		b.activations++
		return Response{Cause: "target_foreground_failed", EffectPossible: true}, nil
	case "release_input":
		return Response{OK: true}, nil
	default:
		return Response{Cause: "unsupported_fixture_action"}, nil
	}
}

func (*activateRecoveryBackend) Close() error { return nil }

func newRecoveryService(t *testing.T, backend Backend) (*Service, *lifecycleProbe) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	db, err := ledger.Open(context.Background(), filepath.Join(t.TempDir(), "computer-use.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginWrite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, migration := range []ledger.Migration{Migration(), CleanupIntentMigration()} {
		for _, statement := range migration.SQL {
			if _, err = tx.Exec(context.Background(), statement); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}

	indicator := &lifecycleProbe{}
	service, err := New(db, backend, indicator, log)
	if err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	service.state.Supported = true
	service.mu.Unlock()
	t.Cleanup(func() { _ = service.Close() })
	return service, indicator
}

func TestRecoverableActivateFailureAllowsFreshObservationAndMutation(t *testing.T) {
	backend := &activateRecoveryBackend{}
	service, _ := newRecoveryService(t, backend)
	owner := Owner{OperationID: "operation-recovery", ConversationID: "conversation-recovery", AgentID: "agent-recovery", TraceID: "start-call"}
	done := make(chan struct{})
	if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("start response=%+v error=%v", out, err)
	}

	first, err := service.Execute(context.Background(), owner, done, Request{Action: "inspect"})
	if err != nil || !first.OK || first.Window == nil || first.ObservationID == "" {
		t.Fatalf("initial inspect response=%+v error=%v", first, err)
	}
	mutate := func(observation string) (Response, error) {
		return service.Execute(context.Background(), owner, done, Request{Action: "set_value", WindowID: "window-1", ElementID: "element-1", ObservationID: observation, Text: "value"})
	}
	if out, err := mutate(first.ObservationID); err != nil || !out.OK {
		t.Fatalf("initial set_value response=%+v error=%v", out, err)
	}
	activation, err := service.Execute(context.Background(), owner, done, Request{Action: "activate", WindowID: "window-1", ObservationID: first.ObservationID})
	if err != nil || activation.Cause != "target_foreground_failed" || !activation.EffectPossible {
		t.Fatalf("activate response=%+v error=%v", activation, err)
	}
	if state := service.Status(); state.Status != "active" {
		t.Fatalf("recoverable activate failure stopped session: %+v", state)
	}
	if out, err := mutate(first.ObservationID); err != nil || out.Cause != "fresh_window_observation_required" {
		t.Fatalf("stale-observation mutation response=%+v error=%v", out, err)
	}
	backend.mu.Lock()
	mutationsBeforeRefresh := backend.mutations
	backend.mu.Unlock()
	if mutationsBeforeRefresh != 1 {
		t.Fatalf("stale observation reached backend; mutation count=%d", mutationsBeforeRefresh)
	}

	refreshed, err := service.Execute(context.Background(), owner, done, Request{Action: "inspect"})
	if err != nil || !refreshed.OK || refreshed.ObservationID == "" || refreshed.ObservationID == first.ObservationID {
		t.Fatalf("refreshed inspect response=%+v error=%v", refreshed, err)
	}
	if out, err := mutate(refreshed.ObservationID); err != nil || !out.OK {
		t.Fatalf("recovery set_value response=%+v error=%v", out, err)
	}
	backend.mu.Lock()
	inspections, mutations, activations := backend.inspections, backend.mutations, backend.activations
	backend.mu.Unlock()
	if inspections != 2 || mutations != 2 || activations != 1 {
		t.Fatalf("unexpected backend calls: inspections=%d mutations=%d activations=%d", inspections, mutations, activations)
	}
	if state := service.Status(); state.Status != "active" {
		t.Fatalf("session did not remain active after recovery: %+v", state)
	}

	service.RequestStop("operator_stop")
	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Stop(stopCtx, "operator_stop"); err != nil {
		t.Fatalf("operator stop: %v", err)
	}
	if state := service.Status(); state.Status != "stopped" || state.Reason != "operator_stop" {
		t.Fatalf("operator stop final state=%+v", state)
	}
	if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || out.Cause != "operator_stopped_operation" {
		t.Fatalf("same-operation restart response=%+v error=%v", out, err)
	}
}

func TestStopSnapshotsLatestHumanInputEpoch(t *testing.T) {
	service, _ := newRecoveryService(t, &activateRecoveryBackend{})
	var mu sync.Mutex
	latest := "human-before-stop"
	readLatest := func() string { mu.Lock(); defer mu.Unlock(); return latest }
	setLatest := func(value string) { mu.Lock(); latest = value; mu.Unlock() }
	owner := Owner{OperationID: "operation-epoch", ConversationID: "conversation-epoch", AgentID: "agent-epoch", HumanInputID: readLatest(), HumanInput: readLatest}
	done := make(chan struct{})
	if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("start response=%+v error=%v", out, err)
	}
	// No computer-use tool call follows this delivered human input. Stop must
	// read its current epoch from the callback instead of using the stale owner.
	setLatest("human-at-stop")
	service.RequestStop("operator_stop")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Stop(ctx, "operator_stop"); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if state := service.Status(); state.Owner.HumanInputID != "human-at-stop" {
		t.Fatalf("stop captured stale human epoch: %+v", state.Owner)
	}
	for _, inputID := range []string{"human-before-stop", "human-at-stop", ""} {
		stale := owner
		stale.HumanInputID = inputID
		if out, err := service.Execute(context.Background(), stale, done, Request{Action: "start"}); err != nil || out.Cause != "operator_stopped_operation" {
			t.Fatalf("stale/agent continuation epoch %q resumed: response=%+v error=%v", inputID, out, err)
		}
	}
	setLatest("human-after-stop")
	continued := owner
	continued.HumanInputID, continued.TraceID = readLatest(), "new-human-start-call"
	if out, err := service.Execute(context.Background(), continued, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("distinct post-stop human epoch did not resume: response=%+v error=%v", out, err)
	}
}

type pendingInputBackend struct {
	cleanupOK bool
	cleanup   chan Request
}

func (b *pendingInputBackend) Execute(_ context.Context, req Request) (Response, error) {
	switch req.Action {
	case "inspect":
		return Response{OK: true, Window: &Window{ID: "window-1", Title: "Fixture"}, Elements: []Element{{ID: "element-1", Role: "edit"}}}, nil
	case "key":
		return Response{Cause: "partial_key_input", EffectPossible: true}, nil
	case "release_input":
		b.cleanup <- req
		if b.cleanupOK {
			return Response{OK: true}, nil
		}
		return Response{Cause: "cleanup_input_unconfirmed"}, nil
	default:
		return Response{OK: true}, nil
	}
}

func (*pendingInputBackend) Close() error { return nil }

func TestPartialKeyCleanupUsesScopedRecipeAndReportsOutcome(t *testing.T) {
	for _, cleanupOK := range []bool{true, false} {
		name := "cleanup_failed"
		if cleanupOK {
			name = "cleanup_succeeded"
		}
		t.Run(name, func(t *testing.T) {
			backend := &pendingInputBackend{cleanupOK: cleanupOK, cleanup: make(chan Request, 1)}
			service, _ := newRecoveryService(t, backend)
			owner := Owner{OperationID: "operation-key", ConversationID: "conversation-key", AgentID: "agent-key"}
			done := make(chan struct{})
			if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || !out.OK {
				t.Fatalf("start response=%+v error=%v", out, err)
			}
			observation, err := service.Execute(context.Background(), owner, done, Request{Action: "inspect"})
			if err != nil || !observation.OK || observation.Window == nil {
				t.Fatalf("inspect response=%+v error=%v", observation, err)
			}
			keyReq := Request{Action: "key", WindowID: observation.Window.ID, ObservationID: observation.ObservationID, Key: "CTRL+A"}
			out, err := service.Execute(context.Background(), owner, done, keyReq)
			if err != nil || out.Cause != "partial_key_input" || !out.EffectPossible {
				t.Fatalf("partial key response=%+v error=%v", out, err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			stopErr := service.Stop(ctx, "operator_stop")
			if cleanupOK && stopErr != nil {
				t.Fatalf("successful cleanup stop: %v", stopErr)
			}
			if !cleanupOK && stopErr == nil {
				t.Fatal("failed cleanup was reported as a successful stop")
			}
			select {
			case cleanup := <-backend.cleanup:
				if cleanup.Action != "release_input" || cleanup.ReleaseAction != "key" || cleanup.Key != "CTRL+A" {
					t.Fatalf("unexpected pending-input cleanup recipe: %+v", cleanup)
				}
			case <-ctx.Done():
				t.Fatal("pending-input cleanup request was not dispatched")
			}
			state := service.Status()
			if cleanupOK && (state.Status != "stopped" || state.Reason == "native_input_cleanup_unconfirmed") {
				t.Fatalf("successful release did not resolve input uncertainty: %+v", state)
			}
			if !cleanupOK && (state.Status != "failed" || state.Reason != "native_input_cleanup_unconfirmed") {
				t.Fatalf("failed release was not preserved as uncertain: %+v", state)
			}
		})
	}
}
