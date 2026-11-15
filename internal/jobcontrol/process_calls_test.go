package jobcontrol

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type processBoundaryPanicLogger struct{}

func (processBoundaryPanicLogger) Enabled(context.Context, slog.Level) bool { return true }
func (processBoundaryPanicLogger) Handle(context.Context, slog.Record) error {
	panic("diagnostic panic")
}
func (h processBoundaryPanicLogger) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h processBoundaryPanicLogger) WithGroup(string) slog.Handler      { return h }

type panicBoundaryProcess struct {
	panicErr                   error
	terminateCalls, closeCalls int
}

func (*panicBoundaryProcess) Identity() seam.HostProcessIdentity {
	return seam.HostProcessIdentity{MachineID: "machine", PID: 42, CreationToken: "token"}
}
func (p *panicBoundaryProcess) Terminate(context.Context) error {
	p.terminateCalls++
	panic(p.panicErr)
}
func (p *panicBoundaryProcess) Close() error { p.closeCalls++; panic(p.panicErr) }
func (*panicBoundaryProcess) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	<-ctx.Done()
	return seam.JobProcessExit{}, ctx.Err()
}
func (*panicBoundaryProcess) ObserveCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	<-ctx.Done()
	return seam.JobProcessExit{}, ctx.Err()
}

type panicActionStore struct {
	seam.JobRepository
	progress int
}

func (s *panicActionStore) SetAction(context.Context, seam.JobTarget, seam.OpaqueID, seam.HostProcessIdentity, seam.JobActionState, string) (seam.JobAction, error) {
	s.progress++
	return seam.JobAction{}, nil
}

func TestCancelTerminationPanicKeepsExactActionPending(t *testing.T) {
	original := errors.New("private diagnostic")
	p := &panicBoundaryProcess{panicErr: original}
	store := &panicActionStore{}
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	ready := make(chan struct{})
	close(ready)
	e := &execution{job: seam.JobRecord{JobTarget: target}, process: p, ready: ready, done: make(chan struct{}), launchCancel: func() {}}
	a := &Authority{Options: Options{Store: store, Logger: slog.New(processBoundaryPanicLogger{})}, live: map[seam.JobTarget]*execution{target: e}}
	admission := seam.JobCancelAdmission{Job: e.job, Action: seam.JobAction{Receipt: seam.JobActionReceipt{CommandID: "command"}}}
	a.executeCancel(admission)
	if p.terminateCalls != 1 || store.progress != 0 {
		t.Fatalf("termination or false progress: %d %d", p.terminateCalls, store.progress)
	}
	e.terminationEvidenceMu.Lock()
	err := e.terminationUnconfirmed["command"]
	e.terminationEvidenceMu.Unlock()
	if !errors.Is(err, errOwnedProcessCallPanicked) || !errors.Is(err, original) {
		t.Fatalf("exact panic cause lost: %v", err)
	}
}

func TestClosePanicRetainsOwnerWithoutBlindRetry(t *testing.T) {
	original := errors.New("private close diagnostic")
	p := &panicBoundaryProcess{panicErr: original}
	store := &cleanupEvidenceStore{}
	a := &Authority{Options: Options{Store: store, Logger: slog.New(processBoundaryPanicLogger{})}}
	e := &execution{process: p}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_ = a.cleanupWithContext(ctx, e, nil)
	if p.closeCalls != 1 || !e.closeFailed.Load() || !e.cleanupUnobservable.Load() || !errors.Is(e.cleanupCloseErr, original) {
		t.Fatalf("panic not held: calls=%d error=%v", p.closeCalls, e.cleanupCloseErr)
	}
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer retryCancel()
	if err := a.recoverOwned(retryCtx, e, true); !errors.Is(err, original) {
		t.Fatalf("original panic unavailable: %v", err)
	}
	if p.closeCalls != 1 {
		t.Fatalf("unknown close repeated: %d", p.closeCalls)
	}
}

func TestPermanentReaderClosePersistsEvidenceWithoutAutomaticRetry(t *testing.T) {
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	store := &cleanupEvidenceStore{}
	p := &panicBoundaryProcess{panicErr: errors.New("unexpected close")}
	capture := &cleanupCapture{}
	e := &execution{job: seam.JobRecord{JobTarget: target}, process: p, capture: capture, outputPending: true, outputAwaitingQuiescence: true, cleanupEvidencePending: true, cleanupCloseErr: seam.ErrJobProcessReaderCloseUnconfirmed}
	e.closeFailed.Store(true)
	e.cleanupUnobservable.Store(true)
	e.holdRelease.Store(true)
	a := &Authority{Options: Options{Store: store, Logger: slog.New(processBoundaryPanicLogger{})}, live: map[seam.JobTarget]*execution{target: e}}
	a.controls.Add(1)
	go a.retryOwnedCleanup(e)
	done := make(chan struct{})
	go func() { a.controls.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("automatic retry did not stop after evidence persistence")
	}
	if !store.called || e.cleanupEvidencePending || p.closeCalls != 0 || capture.finished {
		t.Fatalf("reader hold was not retained: persisted=%v pending=%v close=%d finished=%v", store.called, e.cleanupEvidencePending, p.closeCalls, capture.finished)
	}
}

type unconfirmedTerminationError struct{}

func (unconfirmedTerminationError) Error() string               { return "termination outcome unconfirmed" }
func (unconfirmedTerminationError) ProcessFailureStage() string { return "terminate_unconfirmed" }
func (unconfirmedTerminationError) Unwrap() error {
	return errors.Join(errors.New("other failure"), seam.ErrJobProcessTerminateUnconfirmed)
}

type unconfirmedTerminationProcess struct{ panicBoundaryProcess }

func (*unconfirmedTerminationProcess) Terminate(context.Context) error {
	return unconfirmedTerminationError{}
}

func TestCancelRetainsNativeUnconfirmedTerminationAsPending(t *testing.T) {
	p := &unconfirmedTerminationProcess{}
	store := &panicActionStore{}
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	ready := make(chan struct{})
	close(ready)
	e := &execution{job: seam.JobRecord{JobTarget: target}, process: p, ready: ready, done: make(chan struct{}), launchCancel: func() {}}
	a := &Authority{Options: Options{Store: store, Logger: slog.New(processBoundaryPanicLogger{})}, live: map[seam.JobTarget]*execution{target: e}}
	a.executeCancel(seam.JobCancelAdmission{Job: e.job, Action: seam.JobAction{Receipt: seam.JobActionReceipt{CommandID: "command"}}})
	e.terminationEvidenceMu.Lock()
	err := e.terminationUnconfirmed["command"]
	e.terminationEvidenceMu.Unlock()
	if store.progress != 0 || !terminationRequestUnconfirmed(err) {
		t.Fatalf("unconfirmed termination mislabeled: progress=%d error=%v", store.progress, err)
	}
}
