package main

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type blockingDAGKindOwner struct{ entered, release chan struct{} }

func (*blockingDAGKindOwner) JobDropped(string, bool) error  { return nil }
func (*blockingDAGKindOwner) JobRestored(jobfiles.Job) error { return nil }
func (*blockingDAGKindOwner) JobRestoredDeferred(jobfiles.Job) (func(), error) {
	return nil, nil
}
func (o *blockingDAGKindOwner) JobDroppedDeferred(string, bool) (func(), error) {
	return func() { close(o.entered); <-o.release }, nil
}

func TestDAGKindRegistrationShutdownHandoff(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	svc := joblifecycle.New(h.Jobs, nil)
	owner := &blockingDAGKindOwner{entered: make(chan struct{}), release: make(chan struct{})}
	reg, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	archive := make(chan error, 1)
	go func() { archive <- svc.Archive("one", "test") }()
	select {
	case <-owner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("deferred lifecycle callback did not start")
	}
	if err = drainDAGKindRegistration(reg); !errors.Is(err, joblifecycle.ErrKindRegistrationBusy) {
		t.Fatalf("in-flight callback did not hold shutdown: %v", err)
	}
	if err = h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("pending handoff lost Jobs authority: %v", err)
	}
	select {
	case <-reg.Done():
		t.Fatal("transfer was mistaken for completed drain")
	default:
	}
	reported, panicResult := make(chan struct{}), make(chan any, 1)
	go func() {
		defer func() { panicResult <- recover() }()
		awaitDAGKindRegistration(reg, func(error) { close(reported); panic("diagnostic panic") }, nil)
	}()
	select {
	case <-reported:
	case <-time.After(5 * time.Second):
		t.Fatal("pending diagnostic did not run")
	}
	select {
	case <-panicResult:
		t.Fatal("diagnostic panic escaped before the callback drained")
	default:
	}
	close(owner.release)
	if err = <-archive; err != nil {
		t.Fatal(err)
	}
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("transferred registration did not drain")
	}
	if value := <-panicResult; value != "diagnostic panic" {
		t.Fatalf("diagnostic panic changed: %v", value)
	}
	if err = drainDAGKindRegistration(reg); err != nil {
		t.Fatalf("drained registration: %v", err)
	}
}

func TestRegisterDAGJobsOwnsAtomicKind(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	svc := joblifecycle.New(h.Jobs, nil)
	var reg *joblifecycle.KindRegistration
	if err = registerDAGJobs(svc, &dag.Store{}, &reg); err != nil {
		t.Fatal(err)
	}
	var duplicate *joblifecycle.KindRegistration
	if err = registerDAGJobs(svc, &dag.Store{}, &duplicate); err == nil {
		t.Fatal("duplicate kind replaced the original owner")
	}
	if err = drainDAGKindRegistration(reg); err != nil {
		t.Fatal(err)
	}
	var replacement *joblifecycle.KindRegistration
	if err := registerDAGJobs(svc, &dag.Store{}, &replacement); err != nil {
		t.Fatal(err)
	} else if err := drainDAGKindRegistration(replacement); err != nil {
		t.Fatal(err)
	}
}

// The context blocks only inside the real DAG deletion guard, not in the
// surrounding lifecycle service. This gives the guard a deterministic barrier.
type blockingDAGGuardContext struct {
	context.Context
	entered, release chan struct{}
	once             sync.Once
}

func (c *blockingDAGGuardContext) Err() error {
	pcs := make([]uintptr, 24)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.Function, "internal/dag.(*Store).VerifyJobDeletion") {
			c.once.Do(func() { close(c.entered); <-c.release })
			break
		}
		if !more {
			break
		}
	}
	return c.Context.Err()
}

func TestDAGKindDrainWaitsForEnteredDeleteGuard(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	store, err := dag.NewStore(dag.StoreConfig{Homes: h, Conversations: conversation.NewStore(h, nil), Configuration: config.NewAuthority(config.Config{}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	svc := joblifecycle.New(h.Jobs, nil)
	var reg *joblifecycle.KindRegistration
	if err = registerDAGJobs(svc, store, &reg); err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"run_id":"run","parent":{"conversation_id":"parent","standing_agent_id":"agent"},"state":"completed","tasks":[{"id":"task","attempts":[]}]}`)
	job := jobfiles.Job{ID: "run", Kind: dag.KindDAG, State: jobfiles.StateDone, Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "agent"}, Body: body}
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	ctx := &blockingDAGGuardContext{Context: context.Background(), entered: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(ctx.release) }) })
	deleted := make(chan error, 1)
	go func() { deleted <- svc.DeleteContext(ctx, "run", "test") }()
	select {
	case <-ctx.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("real DAG deletion guard did not enter")
	}
	guardDrain := store.BeginDeletionGuardDrain()
	guardPending, guardPanic := make(chan struct{}), make(chan any, 1)
	go func() {
		defer func() { guardPanic <- recover() }()
		awaitDAGDeletionGuards("deletion_guard", guardDrain, func() { close(guardPending); panic("guard diagnostic panic") }, nil, nil)
	}()
	select {
	case <-guardPending:
	case <-time.After(5 * time.Second):
		t.Fatal("Store guard drain did not observe the entered guard")
	}
	select {
	case <-guardPanic:
		t.Fatal("guard diagnostic panic escaped before the guard returned")
	default:
	}
	pending, finished := make(chan struct{}), make(chan struct{})
	go func() {
		awaitDAGKindRegistration(reg, func(error) { close(pending) }, nil)
		close(finished)
	}()
	select {
	case <-pending:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not observe the entered guard")
	}
	select {
	case <-finished:
		t.Fatal("shutdown released dependencies while the real guard was active")
	default:
	}
	if err := h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("entered guard lost Jobs authority: %v", err)
	}
	release.Do(func() { close(ctx.release) })
	if err := <-deleted; err != nil {
		t.Fatalf("actual deletion guard did not finish: %v", err)
	}
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not finish after guard handoff")
	}
	if value := <-guardPanic; value != "guard diagnostic panic" {
		t.Fatalf("guard diagnostic panic changed: %v", value)
	}
}
