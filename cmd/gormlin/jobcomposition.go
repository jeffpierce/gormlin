package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/sandbox/container"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Recovery reads the jobs home, which boot opens before this runs.
// Recovery runs before any tool admission and never relaunches saved intents.
func buildCommandJobs(ctx context.Context, l *homes.Homes, dataRoot string, log *slog.Logger) (*jobcontrol.Authority, error) {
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
		Launcher: &container.Launcher{Inner: jobprocess.NewWithOptions(log, jobprocess.Options{GuardLogPath: filepath.Join(dataRoot, "logs", "jobguard.log.jsonl")}), Manager: sharedContainerManager(log)}, Owner: owner, Observe: hostprocess.Observe, KillOrphan: jobprocess.KillOrphan, Logger: log,
	})
	if err != nil {
		return nil, err
	}
	recovery, err := authority.Recover(ctx)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("command jobs: recovery: %w", err), closeCommandJobs(authority, log))
	}
	// After recovery has settled the previous run's captures, read the output
	// quota once in the background; the first command waits for it.
	authority.EstablishOutputQuota()
	log.Info("command jobs ready", "module", "jobs", "receipt", true,
		"owner_pid", owner.PID, "owner_creation_token", owner.CreationToken,
		"recovery_inspected", recovery.Inspected, "recovery_interrupted", recovery.Interrupted,
		"recovery_held", recovery.Held, "automatic_relaunch", false)
	return authority, nil
}

func closeCommandJobs(authority *jobcontrol.Authority, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), windowCloseTimeout)
	err := authority.Close(ctx)
	cancel()
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		log.Warn("command jobs shutdown still draining; keeping homes open", "effect", "shutdown_waits_for_job_writers", "module", "jobs", "receipt", true, "cause", err.Error())
		// The shell is already stopped. Retain the homes until owned process
		// callbacks and output writers finish, rather than abandoning job file writers.
		err = authority.Close(context.Background())
	}
	if err != nil {
		log.Error("command jobs shutdown unresolved", "module", "jobs", "receipt", true,
			"cause", err.Error(), "effect", "retained jobs still require cleanup or terminal recovery")
		return err
	}
	log.Info("command jobs shutdown complete", "module", "jobs", "receipt", true)
	return nil
}

// Both authorities share the jobs home.
// The outbox is rebuilt here, not at recovery, because the parents'
// transcripts it consults belong to the conversation store.
func commandJobResults(ctx context.Context, authority *jobcontrol.Authority, conversations *conversation.Store) (seam.JobResultOutbox, seam.JobResultPublisher, error) {
	store, ok := authority.Store.(*jobs.Store)
	if !ok {
		return nil, nil, fmt.Errorf("command jobs: result store is unavailable")
	}
	if _, err := store.RebuildOutbox(ctx, conversations.HoldsInboxSource); err != nil {
		return nil, nil, fmt.Errorf("command jobs: outbox rebuild: %w", err)
	}
	return store, conversation.NewJobResultPublisher(conversations, store.ReadJobResultSource), nil
}
