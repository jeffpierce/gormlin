package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Imports register lifecycle/output migrations before boot opens the ledger.
// Recovery runs before any tool admission and never relaunches saved intents.
func buildCommandJobs(ctx context.Context, l *ledger.Ledger, dataRoot string, log *slog.Logger) (*jobcontrol.Authority, error) {
	owner, err := hostprocess.Current(ctx)
	if err != nil {
		return nil, fmt.Errorf("command jobs: host identity: %w", err)
	}
	objects, err := openImageObjects(dataRoot)
	if err != nil {
		return nil, fmt.Errorf("command jobs: object store: %w", err)
	}
	store := jobs.NewStore(l, log)
	authority, err := jobcontrol.New(jobcontrol.Options{
		Store: store, OutputStore: joboutput.NewStore(l, *objects, store, log),
		Launcher: jobprocess.NewWithOptions(log, jobprocess.Options{GuardLogPath: filepath.Join(dataRoot, "logs", "jobguard.log.jsonl")}), Owner: owner, Observe: hostprocess.Observe, KillOrphan: jobprocess.KillOrphan, Logger: log,
	})
	if err != nil {
		return nil, err
	}
	recovery, err := authority.Recover(ctx)
	if err != nil {
		closeCommandJobs(authority, log)
		return nil, fmt.Errorf("command jobs: recovery: %w", err)
	}
	log.Info("command jobs ready", "module", "jobs", "receipt", true,
		"owner_pid", owner.PID, "owner_creation_token", owner.CreationToken,
		"recovery_inspected", recovery.Inspected, "recovery_interrupted", recovery.Interrupted,
		"recovery_held", recovery.Held, "automatic_relaunch", false)
	return authority, nil
}

func closeCommandJobs(authority *jobcontrol.Authority, log *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
	err := authority.Close(ctx)
	cancel()
	if err != nil {
		log.Warn("command jobs shutdown still draining; keeping ledger open", "module", "jobs", "receipt", true)
		// The shell is already stopped. Retain the ledger until owned process
		// callbacks and output writers finish, rather than abandoning DB writers.
		_ = authority.Close(context.Background())
	}
	log.Info("command jobs shutdown complete", "module", "jobs", "receipt", true)
}

// Both authorities share the operational ledger; job SQL remains job-owned.
func commandJobResults(authority *jobcontrol.Authority, conversations *conversation.Store) (seam.JobResultOutbox, seam.JobResultPublisher, error) {
	store, ok := authority.Store.(*jobs.Store)
	if !ok {
		return nil, nil, fmt.Errorf("command jobs: result store is unavailable")
	}
	return store, conversation.NewJobResultPublisher(conversations, store.ReadJobResultTx), nil
}
