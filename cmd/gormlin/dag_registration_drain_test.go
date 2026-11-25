package main

import (
	"context"
	"errors"
	"testing"
	"time"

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
