package main

import (
	"context"
	"fmt"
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
		log.Warn("command jobs shutdown still draining; keeping homes open", "module", "jobs", "receipt", true)
		// The shell is already stopped. Retain the homes until owned process
		// callbacks and output writers finish, rather than abandoning job file writers.
		_ = authority.Close(context.Background())
	}
	log.Info("command jobs shutdown complete", "module", "jobs", "receipt", true)
}

// Both authorities share the jobs home.
// The outbox is rebuilt here, not at recovery, because the parents'
// transcripts it consults belong to the conversation store.
func commandJobResults(ctx context.Context, authority *jobcontrol.Authority, conversations *conversation.Store) (seam.JobResultOutbox, seam.JobResultPublisher, error) {
	store, ok := authority.Store.(*jobs.Store)
	if !ok {
		return nil, nil, fmt.Errorf("command jobs: result store is unavailable")
	}
	committed := func(ctx context.Context, id seam.OpaqueID, ref string) (bool, error) {
		wake, err := conversations.ReadTranscriptWake(ctx, id, ref)
		return wake != nil, err
	}
	if _, err := store.RebuildOutbox(ctx, committed); err != nil {
		return nil, nil, fmt.Errorf("command jobs: outbox rebuild: %w", err)
	}
	return store, conversation.NewJobResultPublisher(conversations, store.ReadJobResultSource), nil
}
