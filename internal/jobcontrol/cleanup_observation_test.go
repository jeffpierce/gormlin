package jobcontrol

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type blockedCleanupProcess struct {
	closeErr error
	exit     seam.JobProcessExit
	ready    bool
}

func (*blockedCleanupProcess) Identity() seam.HostProcessIdentity {
	return seam.HostProcessIdentity{MachineID: "machine", PID: 42, CreationToken: "token"}
}
func (*blockedCleanupProcess) Terminate(context.Context) error { return nil }
func (p *blockedCleanupProcess) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	<-ctx.Done()
	return p.exit, ctx.Err()
}
func (p *blockedCleanupProcess) ObserveCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	if p.ready {
		return p.exit, nil
	}
	<-ctx.Done()
	return p.exit, ctx.Err()
}
func (p *blockedCleanupProcess) Close() error {
	if p.ready {
		return nil
	}
	return p.closeErr
}

type cleanupEvidenceStore struct {
	seam.JobRepository
	evidence seam.JobSettlement
	called   bool
}

func (*cleanupEvidenceStore) MarkShutdown(context.Context, seam.JobTarget, seam.HostProcessIdentity) (seam.JobRecord, error) {
	return seam.JobRecord{}, nil
}
func (*cleanupEvidenceStore) Get(context.Context, seam.JobTarget) (seam.JobRecord, error) {
	return seam.JobRecord{State: seam.JobRunning}, nil
}
func (*cleanupEvidenceStore) Settle(_ context.Context, _ seam.JobTarget, _ seam.HostProcessIdentity, evidence seam.JobSettlement) (seam.JobRecord, error) {
	return seam.JobRecord{State: seam.JobTerminal, Outcome: evidence.Outcome}, nil
}
func (*cleanupEvidenceStore) Actions(context.Context, seam.JobTarget) ([]seam.JobAction, error) {
	return nil, nil
}
func (s *cleanupEvidenceStore) RecordCleanup(_ context.Context, _ seam.JobTarget, _ seam.HostProcessIdentity, _ *seam.HostProcessIdentity, e seam.JobSettlement) (seam.JobRecord, error) {
	s.evidence = e
	s.called = true
	return seam.JobRecord{}, nil
}

type cleanupCapture struct{ finished, drained bool }

func (*cleanupCapture) Offer(seam.JobOutputSource, []byte) {}
func (c *cleanupCapture) Finish(_ context.Context, drained bool) (seam.JobOutputCoverage, error) {
	c.finished = true
	c.drained = drained
	return seam.JobOutputCoverage{}, nil
}
func (*cleanupCapture) Snapshot(context.Context) (seam.JobOutputCoverage, error) {
	return seam.JobOutputCoverage{}, nil
}

func TestCleanupCloseFailureRetainsEvidenceAndOpenOutputOnObservationTimeout(t *testing.T) {
	closeErr := errors.New("reader close failed")
	code := int64(23)
	prior := seam.JobProcessExit{RootExited: true, RootExitCode: &code}
	process := &blockedCleanupProcess{closeErr: closeErr}
	capture := &cleanupCapture{}
	store := &cleanupEvidenceStore{}
	a := &Authority{Options: Options{Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	e := &execution{process: process, capture: capture, pendingSettlement: &seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "observed_settlement_pending", Exit: &prior}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	started := time.Now()
	exit := a.cleanupWithContext(ctx, e, &prior)
	if time.Since(started) > time.Second {
		t.Fatal("cleanup observer did not honor its deadline")
	}
	if !errors.Is(e.cleanupCloseErr, closeErr) || !e.closeFailed.Load() || !e.holdRelease.Load() {
		t.Fatal("close failure or owner hold lost")
	}
	if !exit.RootExited || exit.GroupEmpty || exit.RootExitCode == nil || *exit.RootExitCode != code {
		t.Fatalf("prior exact exit lost: %+v", exit)
	}
	a.finishOutput(e, exit.OutputDrainComplete, exit.GroupEmpty)
	if capture.finished || !e.outputPending || !e.outputAwaitingQuiescence {
		t.Fatal("output finalized before callbacks were joined")
	}
	// Recovery must not close output while the same close failure persists.
	retryCtx, retryCancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer retryCancel()
	if err := a.recoverOwned(retryCtx, e, false); !errors.Is(err, closeErr) {
		t.Fatalf("close failure not retained on recovery: %v", err)
	}
	if capture.finished {
		t.Fatal("recovery finalized output before callback quiescence")
	}
	if !store.called || store.evidence.Exit == nil || !store.evidence.Exit.RootExited || store.evidence.Exit.RootExitCode == nil || *store.evidence.Exit.RootExitCode != code || store.evidence.Exit.GroupEmpty {
		t.Fatalf("cleanup persistence lost prior exit evidence: %+v", store.evidence.Exit)
	}
	process.ready = true
	process.exit = seam.JobProcessExit{RootExited: true, GroupEmpty: true, RootExitCode: &code, OutputDrainComplete: true}
	if err := a.recoverOwned(context.Background(), e, false); err != nil {
		t.Fatalf("later observed cleanup: %v", err)
	}
	if !capture.finished || capture.drained {
		t.Fatalf("later cleanup failed to preserve original drain evidence: %+v", capture)
	}
	if !errors.Is(e.cleanupCloseErr, closeErr) {
		t.Fatal("later cleanup erased the original close failure")
	}
}
