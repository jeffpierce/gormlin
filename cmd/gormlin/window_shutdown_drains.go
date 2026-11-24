package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
)

// awaitDAGShutdownDrains waits, inside the shared shutdown budget, for the DAG
// uses that still reference the window's dependencies: the Jobs kind
// registration, then entered admissions, worktree offers and deletion guards.
// A drain that does not finish is logged with what it was waiting on and
// abandoned; it never holds the process.
func (w *windowStartup) awaitDAGShutdownDrains(registration *joblifecycle.KindRegistration, dagStore *dag.Store, budget *shutdownBudget) {
	started := time.Now()
	if registration != nil {
		drained := awaitDAGKindRegistration(registration, func(err error) {
			w.log.Warn("DAG job registration drain remains pending", "module", "jobs", "receipt", true,
				"cause", err, "effect", "shutdown waits for the exact registration to drain, up to the shutdown budget")
		}, budget)
		w.logDrain("dag-kind-registration", "jobs", drained, started, 0, nil)
	}
	if dagStore == nil {
		return
	}
	// Admissions: a held one (failed or interrupted, no goroutine in it) keeps
	// its Jobs use for recovery reads that die with the process, so shutdown
	// releases it; the run keeps its durable pending attempt for the next boot.
	started = time.Now()
	admissionDrain := dagStore.BeginAdmissionDrain()
	release := func() {
		for _, use := range dagStore.ReleaseHeldAdmissions() {
			w.log.Info("DAG held admission released at shutdown", "module", "dag", "receipt", true,
				"run_id", use.RunID, "task_id", use.TaskID, "attempt_id", use.AttemptID, "cause", use.Cause,
				"effect", "its Jobs use was returned; the run keeps its pending attempt and the next boot settles it as interrupted")
		}
	}
	release()
	drained := awaitDAGDeletionGuards("dag-admission-drain", admissionDrain, func() {
		w.log.Warn("DAG admission drain remains pending", "module", "dag", "receipt", true,
			"effect", "shutdown waits for entered admissions to return, up to the shutdown budget")
	}, budget, release)
	w.logDagDrain("admission", "dag", drained, started, dagStore)
	started = time.Now()
	drained = awaitDAGDeletionGuards("dag-worktree-offer-drain", dagStore.BeginWorktreeOfferDrain(), func() {
		w.log.Warn("DAG worktree offer drain remains pending", "module", "dag", "receipt", true,
			"effect", "shutdown waits for entered worktree offers to return, up to the shutdown budget")
	}, budget, nil)
	w.logDagDrain("worktree_offer", "dag", drained, started, dagStore)
	started = time.Now()
	drained = awaitDAGDeletionGuards("dag-deletion-guard-drain", dagStore.BeginDeletionGuardDrain(), func() {
		w.log.Warn("DAG deletion guard drain remains pending", "module", "jobs", "receipt", true,
			"effect", "shutdown waits for entered deletion guards to return, up to the shutdown budget")
	}, budget, nil)
	w.logDagDrain("deletion_guard", "jobs", drained, started, dagStore)
}

func (w *windowStartup) logDagDrain(drain, module string, drained bool, started time.Time, store *dag.Store) {
	total, named := 0, []dag.ShutdownUse(nil)
	if !drained {
		total, named = store.PendingShutdownUses(drain)
	}
	ids := make([]string, 0, len(named))
	for _, use := range named {
		ids = append(ids, fmt.Sprintf("run=%s task=%s attempt=%s cause=%s", use.RunID, use.TaskID, use.AttemptID, use.Cause))
	}
	w.logDrain("dag-"+strings.ReplaceAll(drain, "_", "-")+"-drain", module, drained, started, total, ids)
}

func (w *windowStartup) logDrain(stage, module string, drained bool, started time.Time, pending int, ids []string) {
	elapsed := time.Since(started).Milliseconds()
	w.log.Info("shutdown stage timing", "module", "cli", "stage", stage, "elapsed_ms", elapsed, "completed", drained)
	if drained {
		return
	}
	w.log.Warn("shutdown drain timed out", "module", module, "receipt", true, "stage", stage, "elapsed_ms", elapsed,
		"budget_ms", shutdownBudgetTotal.Milliseconds(), "pending_count", pending, "pending", ids,
		"cause", "entered uses did not return inside the shutdown budget",
		"effect", "the next boot settles them as interrupted; the shutdown continues and the process exits")
}

// closeFinalOwners is the last of the shutdown: the startup owner, the normal
// graph's owners and the shell. prior carries the earlier steps' errors.
func (w *windowStartup) closeFinalOwners(prior error) error {
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	w.startup.Close()
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	result := prior
	if w.remote != nil {
		result = errors.Join(result, w.remote.Close())
	}
	w.startupDAG.Close()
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
