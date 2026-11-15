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
	if err := svc.RegisterDeleteGuard(goals.KindGoal, goals.VerifyJobDeletion); err != nil {
		return nil, err
	}
	if err := svc.RegisterDeleteGuard(jobs.KindCommand, func(ctx context.Context, job jobfiles.Job) error {
		return goals.VerifyCommandJobDisposition(ctx, l.Jobs, job)
	}); err != nil {
		return nil, err
	}
	// Until the conversation owner is composed, a transferred foreground
	// result cannot be pinned through the deletion commit.
	if err := svc.SetDeleteFence(jobs.KindCommand, func(ctx context.Context, job jobfiles.Job) (func(), error) {
		return nil, jobs.VerifyDeleteResult(ctx, job, nil)
	}); err != nil {
		return nil, err
	}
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
	if err := svc.RegisterDeleteGuard(conversation.ChildJobKind, store.VerifyChildJobDeletion); err != nil {
		return err
	}
	return svc.SetDeleteFence(jobs.KindCommand, func(ctx context.Context, job jobfiles.Job) (func(), error) {
		result, err := jobs.DeleteResultToPreserve(job)
		if err != nil || result == nil {
			return nil, err
		}
		return store.ProtectJobResultForDeletion(ctx, svc.JobFiles(), *result)
	})
}

func registerDAGJobs(svc *joblifecycle.Service, store *dag.Store, slot **joblifecycle.KindRegistration) error {
	return svc.RegisterOwnedKindInto(dag.KindDAG, store, dag.ArchivePrincipal, store.VerifyJobDeletion, slot)
}
