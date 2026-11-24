package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/heartbeatruntime"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	toolsdag "github.com/jeffpierce/gormlin/internal/tools/dag"
	toolsschedule "github.com/jeffpierce/gormlin/internal/tools/schedule"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

func (c *normalComposition) dagStoreStage(ctx context.Context) error {
	w := c.w
	d := c.d
	var err error
	c.dagStore, c.producerFactory, err = w.composeDAGStore(d, c.pools, c.normal.authority.IsOperatorWaiting, c.normal.authority.ResolveWorkspaceSelection)
	if err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) dagRegistration(ctx context.Context) (err error) {
	w := c.w
	// The composition owns its slot before publication. If registration
	// unwinds after installing a token, the exact token retains its retry owner.
	defer func() {
		prior := recover()
		if (prior != nil || err != nil) && c.dagKind != nil {
			c.dagKind.Transfer()
		}
		if prior != nil {
			panic(prior)
		}
	}()
	if c.dagKind != nil {
		select {
		case <-c.dagKind.Done():
			c.dagKind = nil
		default:
			return joblifecycle.ErrKindRegistrationBusy
		}
	}
	return registerDAGJobs(w.jobFiles, c.dagStore, &c.dagKind)
}

func (c *normalComposition) dagBindings(ctx context.Context) error {
	w := c.w
	c.normal.goals.SetGoalDAGRunReader(c.dagStore)
	w.store.SetDAGRunCallerReader(c.dagStore.RunCallerOperation)
	c.normal.goalUsage.Start() // recovery needs the run reader just wired
	c.dagStore.SetGoalExecutionReader(c.goalAuthority)
	c.dagStore.SetGoalStateReader(c.goalAuthority)
	c.normal.authority.SetDAGGoalSourceReader(c.dagStore)
	w.store.SetDAGWorkerTargetQualifier(c.dagStore.QualifyWorkerTarget)
	return nil
}

func (c *normalComposition) reviewStage(ctx context.Context) error {
	w := c.w
	d := c.d
	var err error
	c.normal.review, c.normal.runArtifacts, err = w.composeReview(ctx, d, c.dagStore, &c.review)
	if err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) reviewProducers(ctx context.Context) error {
	c.producerFactory = withReviewFeedbackProducer(c.producerFactory, c.normal.review)
	c.producerFactory = withTeamsDeliveryProducer(c.producerFactory, c.normal.teams)
	return nil
}

func (c *normalComposition) heartbeats(ctx context.Context) error {
	w := c.w
	d := c.d
	var err error
	if c.heartbeatStore == nil {
		c.heartbeatStore = heartbeat.NewStore(d.homes, w.log)
	}
	// A heartbeat's wake settles when its conversation's inbox item or turn moves.
	work := c.normal.stateHub.Subscribe(seam.StateTopicConversationInbox, seam.StateTopicGlobalWork)
	// A trigger schedule is made due by an MCP resource notice (heartbeat_triggers.go).
	subscriptions, wants := heartbeatTriggerReaders(c.normal.mcpClients)
	c.normal.heartbeats, err = heartbeatruntime.New(ctx, heartbeatruntime.Config{Homes: d.homes, Store: c.heartbeatStore, Conversations: w.store, Configuration: d.configAuthority, Endpoint: w.surface.Endpoint, Lifetime: w.ctx, Logger: w.log, Activity: c.normal.authority,
		WorkChanges: work.C(), Subscriptions: subscriptions, ResourceWants: wants})
	if err == nil {
		attachHeartbeatTriggers(c.normal.mcpClients, c.normal.heartbeats)
	}
	return err
}

func (c *normalComposition) heartbeatTools(ctx context.Context) error {
	w := c.w
	c.producerFactory = withHeartbeatProducer(c.producerFactory, c.normal.heartbeats)
	w.registry.MustMountFamily(tools.AgentsFamily, tools.Member{Prefix: "schedule_", Def: toolsschedule.Definition(),
		Handler: toolsschedule.Handler(toolsschedule.Config{Lifetime: w.ctx, Control: c.normal.heartbeats, Endpoint: c.normal.heartbeats.Endpoint, Log: w.log})})
	return nil
}

func (c *normalComposition) dagRuntime(ctx context.Context) error {
	w := c.w
	var err error
	// Event-driven: a pass runs when a run file is written, the work state moves or the configuration changes,
	// plus one catch-up pass once the host is published.
	c.normal.dag, err = dagcontrol.New(w.ctx, dagcontrol.Config{Store: c.dagStore, Conversations: w.store, Messages: c.normal.authority, Logger: w.log,
		// The evidence loop waits for Ready, after review has installed artifacts.
		RefreshRunEvidence: func(ctx context.Context, runID seam.OpaqueID) error {
			return c.normal.runArtifacts.RefreshRunEvidence(ctx, runID)
		},
		RunChanges: c.d.homes.Jobs.ObserveChanges, SubscribeConfig: c.d.configAuthority.Subscribe, Ready: w.publishedCh,
		MergeConflictWake: &dagcontrol.MergeConflictWakeConfig{
			Principal:      w.surface.Endpoint.PrincipalID,
			ConfigRevision: func() uint64 { return c.d.configAuthority.Current().Revision },
			OwnerTargets:   goalruntime.NewTargetResolver(w.store),
			ReadGoalTarget: func(ctx context.Context, owner dag.MergeConflictOwner, active bool) (seam.GoalTarget, error) {
				return toolsdag.ReadMergeGoalTarget(ctx, c.goalAuthority, owner, active)
			},
		},
	})
	if err != nil {
		return err
	}
	// A steer addressed to a worker waiting on a hold answers that hold.
	c.normal.authority.SetHoldAnswerer(c.normal.dag.AnswerHeldOperation)
	// Stop and Cancel can use the exact owner now. The executor still waits
	// on publishedCh before recovering and admitting retained attempts.
	w.startupDAG.Store(c.normal.dag)
	return nil
}

func (w *windowStartup) startupDAGOwner() seam.DAGControl {
	if owner := w.startupDAG.Load(); owner != nil {
		return owner
	}
	return nil
}

func (c *normalComposition) jobTools(ctx context.Context) error {
	w := c.w
	d := c.d
	c.normal.goals.SetDAGRunStopper(goalDAGRunStopper(c.normal.dag, w.surface.Endpoint))
	w.registerJobsSystemTools(d, c.normal, c.dagStore, c.goalAuthority)
	return nil
}

func (c *normalComposition) jobResultsStage(ctx context.Context) error {
	w := c.w
	var err error
	c.jobResults, c.jobPublisher, err = commandJobResults(ctx, w.jobs, w.store)
	if err != nil {
		return err
	}
	return nil
}

func (c *normalComposition) workRuntime(ctx context.Context) error {
	w := c.w
	d := c.d
	var err error
	// Event-driven: a pass runs when enrolled work, an inbox or a job result moves, or the configuration
	// changes, plus one catch-up pass once the host is published.
	c.normal.work, err = workexecution.New(w.ctx, workexecution.Config{JobResults: c.jobResults, JobPublisher: c.jobPublisher, Store: w.store, Messages: c.normal.authority, Endpoint: w.surface.Endpoint, ReadConfig: d.configAuthority.Read, Logger: w.log, OpenProducer: c.producerFactory, GoalChildren: c.normal.goals,
		SubscribeConfig: d.configAuthority.Subscribe, Ready: w.publishedCh})
	if err != nil {
		return err
	}
	return nil
}
