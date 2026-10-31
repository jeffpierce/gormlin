package main

import (
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/jobs"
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
	return svc, nil
}

func registerChildJobs(svc *joblifecycle.Service, store *conversation.Store) error {
	return svc.Register(conversation.ChildJobKind, store)
}

func registerDAGJobs(svc *joblifecycle.Service, store *dag.Store) error {
	return svc.Register(dag.KindDAG, store)
}
