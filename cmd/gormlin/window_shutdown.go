package main

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
)

// shutdownOwners retires the window's owners after the native window closed.
// Every wait in it shares one 5 s budget (shutdown_budget.go): a wait that runs
// out is logged with what it was waiting on, the shutdown carries on and the
// process exits, and the next boot's interrupted-work pass settles whatever was
// left. The exit marker says shutting_down from here; only the end of the whole
// shutdown (boot_shutdown.go) writes clean, or shutdown_incomplete when a wait
// ran out.
func (w *windowStartup) shutdownOwners() error {
	started := time.Now()
	budget := newShutdownBudget(w.log, shutdownBudgetTotal)
	recordExitShuttingDown("shutdown", false)
	w.log.Info("shutdown begun", "module", "cli", "budget_ms", shutdownBudgetTotal.Milliseconds())
	w.retireShellChannel("host_shutdown")
	w.mu.Lock()
	w.closing = true
	w.mu.Unlock()
	// The native source is retired; join callback bodies before they can
	// create a final repost, route or browser-settlement child behind a join.
	budget.step("retire-shell-observers", func() {
		if host := w.sh.CEFHost(); host != nil {
			_ = host.RetireShellObservers(context.Background())
		}
	})
	budget.step("recovery-suspend", func() { _ = w.recovery.suspend(context.Background(), true) })
	computerErr, _ := budget.stepErr("computer-use-close", func() error {
		if w.computer != nil {
			w.computer.RequestStop("host_shutdown")
		}
		w.gate.Close()
		if w.computer != nil {
			return w.computer.Close()
		}
		return nil
	})
	laneErr, _ := budget.stepErr("lanes-close", func() error {
		closeCtx, stop := context.WithTimeout(context.Background(), windowCloseTimeout)
		err := w.lanes.Close(closeCtx)
		stop()
		// A lane close that ran past its own budget rejoins the retained drain;
		// the shutdown budget, not this call, now bounds how long that may take.
		if err != nil {
			err = errors.Join(err, w.lanes.Close(context.Background()))
		}
		return err
	})
	// Cancellation is signalled above; retain shared owners until admitted
	// startup work acknowledges it, as far as the budget allows.
	budget.step("startup-workers-wait", w.workers.Wait)
	budget.step("startup-reposts-wait", w.reposts.Wait)
	if w.closeWork.attempt != nil {
		budget.step("close-work-attempt-wait", func() { _ = w.closeWork.attempt.Wait(context.Background()) })
	}
	if n := w.closeWork.normal; n != nil && n.facePermissions != nil {
		budget.step("face-permissions-wait", func() { _ = n.facePermissions.WaitForClose(context.Background()) })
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
	w.awaitDAGShutdownDrains(registration, dagStore, budget)
	// A cancellation-aware finalizer retains its owners until it has returned.
	// It is bounded too: past the budget the process exits and the next boot
	// settles what it left.
	prior := errors.Join(w.sh.Err(), laneErr, computerErr)
	result, _ := budget.stepErr("finalize-owners", func() error { return w.closeFinalOwners(prior) })
	if timedOut := budget.timedOut(); len(timedOut) > 0 {
		noteShutdownIncomplete(timedOut)
		w.log.Warn("shutdown budget exhausted", "module", "cli", "receipt", true, "budget_ms", shutdownBudgetTotal.Milliseconds(),
			"timed_out", timedOut, "cause", "a shutdown wait did not finish inside the shared budget",
			"effect", "the shutdown carried on and the process exits; the exit marker says shutdown_incomplete and the next boot settles what was left as interrupted")
	}
	w.log.Info("shutdown stage timing", "module", "cli", "stage", "owners-total", "elapsed_ms", time.Since(started).Milliseconds(),
		"completed", len(budget.timedOut()) == 0)
	return result
}
