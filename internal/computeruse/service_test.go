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

type lifecycleProbe struct {
	mu      sync.Mutex
	state   State
	visible bool
}

func (p *lifecycleProbe) Show(state State, _ func(string)) error {
	p.mu.Lock()
	p.state, p.visible = state, true
	p.mu.Unlock()
	return nil
}
func (p *lifecycleProbe) Update(state State) error {
	p.mu.Lock()
	p.state = state
	p.mu.Unlock()
	return nil
}
func (p *lifecycleProbe) Hide() error {
	p.mu.Lock()
	p.visible = false
	p.mu.Unlock()
	return nil
}
func (p *lifecycleProbe) snapshot() (State, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state, p.visible
}

type blockingBackend struct {
	indicator *lifecycleProbe
	started   chan struct{}
	observed  State
	visible   bool
}

func (b *blockingBackend) Execute(ctx context.Context, req Request) (Response, error) {
	switch req.Action {
	case "inspect":
		b.observed, b.visible = b.indicator.snapshot()
		close(b.started)
		select {
		case <-ctx.Done():
			return Response{Cause: "cancelled"}, ctx.Err()
		case <-time.After(5 * time.Second):
			return Response{Cause: "fixture_timeout"}, nil
		}
	case "release_input":
		return Response{OK: true}, nil
	default:
		return Response{OK: true}, nil
	}
}
func (*blockingBackend) Close() error { return nil }

func TestStopRevokesBlockedReadAndExactOwner(t *testing.T) {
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
	backend := &blockingBackend{indicator: indicator, started: make(chan struct{})}
	service, err := New(db, backend, indicator, log)
	if err != nil {
		t.Fatal(err)
	}
	// Keep this lifecycle witness runnable on hosts without a native backend.
	service.mu.Lock()
	service.state.Supported = true
	service.mu.Unlock()
	t.Cleanup(func() {
		_ = service.Close()
	})

	owner := Owner{OperationID: "operation-one", ConversationID: "conversation-one", AgentID: "agent-one", TraceID: "start-call"}
	done := make(chan struct{})
	if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("start response=%+v error=%v", out, err)
	}
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		_, _ = service.Execute(context.Background(), owner, done, Request{Action: "inspect"})
	}()
	select {
	case <-backend.started:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked inspect did not reach backend")
	}
	if backend.observed.Action != "inspect" || !backend.visible || backend.observed.Status != "active" {
		t.Fatalf("backend ran before visible active action state: state=%+v visible=%v", backend.observed, backend.visible)
	}

	service.RequestStop("operator_stop")
	stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := service.Stop(stopCtx, "operator_stop"); err != nil {
		t.Fatalf("stop cleanup: %v", err)
	}
	select {
	case <-readDone:
	case <-stopCtx.Done():
		t.Fatal("blocked read did not return after Stop revoked its session")
	}
	if state := service.Status(); state.Status != "stopped" {
		t.Fatalf("stopped state=%+v", state)
	}
	if out, err := service.Execute(context.Background(), owner, done, Request{Action: "start"}); err != nil || out.Cause != "operator_stopped_operation" {
		t.Fatalf("same-operation restart response=%+v error=%v", out, err)
	}

	accepted := Owner{OperationID: "operation-two", ConversationID: "conversation-two", AgentID: "agent-two", TraceID: "new-start-call"}
	newDone := make(chan struct{})
	if out, err := service.Execute(context.Background(), accepted, newDone, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("new accepted operation response=%+v error=%v", out, err)
	}
	spoof := accepted
	spoof.AgentID = "different-agent"
	if out, err := service.Execute(context.Background(), spoof, newDone, Request{Action: "stop"}); err != nil || out.Cause != "session_owner_changed" {
		t.Fatalf("different-agent Stop response=%+v error=%v", out, err)
	}
	if state := service.Status(); state.Status != "active" || state.Owner.AgentID != accepted.AgentID {
		t.Fatalf("spoofed owner changed session: %+v", state)
	}
}
