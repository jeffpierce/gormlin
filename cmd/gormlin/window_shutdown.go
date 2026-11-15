package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
)

func (w *windowStartup) shutdownOwners() error {
	w.retireShellChannel("host_shutdown")
	w.mu.Lock()
	w.closing = true
	w.mu.Unlock()
	// The native source is retired; join callback bodies before they can
	// create a final repost, route or browser-settlement child behind a join.
	if host := w.sh.CEFHost(); host != nil {
		_ = host.RetireShellObservers(context.Background())
	}
	_ = w.recovery.suspend(context.Background(), true)
	if w.computer != nil {
		w.computer.RequestStop("host_shutdown")
	}
	w.gate.Close()
	var computerErr error
	if w.computer != nil {
		computerErr = w.computer.Close()
	}
	closeCtx, stop := context.WithTimeout(context.Background(), windowCloseTimeout)
	laneErr := w.lanes.Close(closeCtx)
	stop()
	// A budget records a delay, never permission to free dependencies still
	// referenced by an admitted route. Rejoin the retained drain before cleanup.
	if laneErr != nil {
		laneErr = errors.Join(laneErr, w.lanes.Close(context.Background()))
	}
	// Cancellation is signalled above; retain shared owners until admitted
	// startup work acknowledges it, even if the lane drain budget expires.
	w.workers.Wait()
	w.reposts.Wait()
	if w.closeWork.attempt != nil {
		_ = w.closeWork.attempt.Wait(context.Background())
	}
	if n := w.closeWork.normal; n != nil && n.facePermissions != nil {
		_ = n.facePermissions.WaitForClose(context.Background())
	}
	// Stop lifecycle ingress before closing the dependencies used by an
	// already-entered DAG deletion guard. The partial graph owns the same
	// registration even if later composition stages never completed.
	w.finalizeMu.Lock()
	var registration *joblifecycle.KindRegistration
	var dagStore *dag.Store
	if w.composition != nil {
		registration = w.composition.dagKind
		dagStore = w.composition.dagStore
	}
	w.finalizeMu.Unlock()
	if registration != nil {
		awaitDAGKindRegistration(registration, func(err error) {
			w.log.Warn("DAG job registration drain remains pending", "module", "jobs", "receipt", true,
				"cause", err, "effect", "shutdown retains callback dependencies until the exact registration drains")
		})
	}
	if dagStore != nil {
		admissionDrain := dagStore.BeginAdmissionDrain()
		awaitDAGDeletionGuards(admissionDrain, func() {
			w.log.Warn("DAG admission drain remains pending", "module", "dag", "receipt", true,
				"effect", "shutdown retains dependencies until entered admissions reconcile")
		})
		offerDrain := dagStore.BeginWorktreeOfferDrain()
		awaitDAGDeletionGuards(offerDrain, func() {
			w.log.Warn("DAG worktree offer drain remains pending", "module", "dag", "receipt", true,
				"effect", "shutdown retains callback dependencies until entered worktree offers return")
		})
		deletionGuardDrain := dagStore.BeginDeletionGuardDrain()
		awaitDAGDeletionGuards(deletionGuardDrain, func() {
			w.log.Warn("DAG deletion guard drain remains pending", "module", "jobs", "receipt", true,
				"effect", "shutdown retains callback dependencies until entered deletion guards return")
		})
	}
	// A cancellation-aware finalizer retains its owners until it has returned.
	// Never close its homes/runtime out from under a partially built authority.
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	w.startup.Close()
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	result := errors.Join(w.sh.Err(), laneErr, computerErr)
	if normal != nil {
		result = errors.Join(result, normal.closeOwners())
	}
	shellCtx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
	result = errors.Join(result, w.sh.Stop(shellCtx))
	cancel()
	if normal != nil && normal.authority != nil {
		normal.authority.Close()
	}
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "shutdown-session", "failed", result != nil)
	return result
}
