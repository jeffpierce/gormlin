package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
)

// newJobLifecycle opens the one archive/unarchive/delete authority over the
// jobs home and registers the kinds whose owners exist at this point: command
// jobs, and goals (which keep no in-process copy). Child assignments and DAG
// runs register when their stores are composed.
func newJobLifecycle(l *homes.Homes, commandJobs *jobcontrol.Authority, log *slog.Logger) (*joblifecycle.Service, error) {
	svc := joblifecycle.New(l.Jobs, log)
	store, ok := commandJobs.Store.(*jobs.Store)
	if !ok {
		return nil, fmt.Errorf("job lifecycle: command job store is unavailable")
	}
	if err := svc.Register(jobs.KindCommand, store); err != nil {
		return nil, err
	}
	if err := svc.Register(goals.KindGoal, joblifecycle.Uncached{}); err != nil {
		return nil, err
	}
	if err := svc.RegisterArchivePrincipal(jobs.KindCommand, jobs.ArchivePrincipal); err != nil {
		return nil, err
	}
	if err := svc.RegisterArchivePrincipal(goals.KindGoal, goals.ArchivePrincipal); err != nil {
		return nil, err
	}
	// A finished command job deletes on request (gormlin:189). The storage sweep deletes finished command jobs too
	// (gormlin:199); for that unattended delete only, the store keeps a job whose result is still owed to its
	// conversation or that may still hold process resources.
	if err := svc.RegisterDeleteGuard(jobs.KindCommand, store.VerifyUnattendedDelete); err != nil {
		return nil, err
	}
	// A finished goal deletes on request too; the "job deleted" line names the goals whose records still list a job.
	svc.SetDeleteReferences(func(ctx context.Context, job jobfiles.Job) ([]string, error) {
		return goals.JobReferences(ctx, l.Jobs, job.ID)
	})
	return svc, nil
}

// registerEmbeddingSetupJobs connects the setup owner's retained job evidence
// and deletion guard once that owner has been composed against the jobs home.
func registerEmbeddingSetupJobs(svc *joblifecycle.Service, owner *onboardinglocal.Manager) error {
	if svc == nil || owner == nil {
		return fmt.Errorf("job lifecycle: embedding setup owner is unavailable")
	}
	if err := svc.Register(onboardinglocal.SetupJobKind, owner); err != nil {
		return err
	}
	if err := svc.RegisterArchivePrincipal(onboardinglocal.SetupJobKind, onboardinglocal.SetupJobArchivePrincipal); err != nil {
		return err
	}
	return svc.RegisterDeleteGuard(onboardinglocal.SetupJobKind, owner.VerifySetupJobDeletion)
}

// enableEmbeddingSetupJobs is called after the manager binds this exact store.
// A registration failure leaves setup admission disabled.
func enableEmbeddingSetupJobs(svc *joblifecycle.Service, owner *onboardinglocal.Manager, store *jobfiles.Store) error {
	if svc == nil || owner == nil || store == nil || svc.JobFiles() != store {
		return fmt.Errorf("job lifecycle: embedding setup jobs home is unavailable or mismatched")
	}
	if err := registerEmbeddingSetupJobs(svc, owner); err != nil {
		return err
	}
	return owner.EnableSetupJobLifecycle()
}

func registerChildJobs(svc *joblifecycle.Service, store *conversation.Store) error {
	if err := svc.Register(conversation.ChildJobKind, store); err != nil {
		return err
	}
	if err := svc.RegisterArchivePrincipal(conversation.ChildJobKind, conversation.ArchivedChildPrincipal); err != nil {
		return err
	}
	return svc.RegisterDeleteGuard(conversation.ChildJobKind, store.VerifyChildJobDeletion)
}

func registerDAGJobs(svc *joblifecycle.Service, store *dag.Store, slot **joblifecycle.KindRegistration) error {
	// A finished DAG run, goal-tagged or not, has no delete check of its own (gormlin:189).
	return svc.RegisterOwnedKindInto(dag.KindDAG, store, dag.ArchivePrincipal, nil, slot)
}
