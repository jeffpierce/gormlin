package workexecution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	pageSize        = 25
	maxSendsPerTick = 2
	defaultInterval = time.Second
	maxBackoff      = time.Minute
	maxCacheEntries = 4096
)

// Config contains the host-owned resources needed by the enrolled executor.
// It deliberately carries concrete authorities: a page or saved identity is
// never enough to manufacture a producer or send capability.
type Config struct {
	JobResults   seam.JobResultOutbox
	JobPublisher seam.JobResultPublisher
	Store        *conversation.Store
	Messages     *message.Authority
	Endpoint     seam.SurfaceEndpoint
	ReadConfig   func(context.Context) (config.Snapshot, error)
	OpenProducer func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error)
	GoalChildren interface {
		GoalExecutionForOperation(context.Context, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		GoalExecutionForDAGWorkOrigin(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		GoalExecutionForChildOrigin(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		RecordGoalChildOriginOutcomeUnnotified(context.Context, seam.OpaqueID, seam.OpaqueID, string, time.Time) error
		NotifyGoalAccountingChange(context.Context, seam.OpaqueID)
	}
	Logger   *slog.Logger
	Interval time.Duration
}

// Executor reconciles durable work enrollments. It does not own MessageAuthority
// or provider resources; Close only stops this executor's admissions.
type Executor struct {
	jobResults   seam.JobResultOutbox
	jobPublisher seam.JobResultPublisher
	store        *conversation.Store
	messages     *message.Authority
	endpoint     seam.SurfaceEndpoint
	readConfig   func(context.Context) (config.Snapshot, error)
	openProducer func(context.Context, context.Context, seam.WorkProducerIdentity) (*conversation.WorkProducer, error)
	goalChildren interface {
		GoalExecutionForOperation(context.Context, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		GoalExecutionForDAGWorkOrigin(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		GoalExecutionForChildOrigin(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.GoalExecutionCaptureReply, error)
		RecordGoalChildOriginOutcomeUnnotified(context.Context, seam.OpaqueID, seam.OpaqueID, string, time.Time) error
		NotifyGoalAccountingChange(context.Context, seam.OpaqueID)
	}
	log      *slog.Logger
	interval time.Duration
	notes    diag.Transition

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	close  sync.Once

	mu           sync.Mutex
	cursor       int64
	backoff      map[string]retryState
	parked       map[string]struct{}
	sourceCursor map[string]string
	published    map[string]struct{}
	reconcileMu  sync.Mutex
}

type retryState struct {
	until time.Time
	delay time.Duration
}

// New starts one bounded reconciliation goroutine.
func New(ctx context.Context, cfg Config) (*Executor, error) {
	if ctx == nil {
		return nil, fmt.Errorf("workexecution: nil context")
	}
	if (cfg.JobResults == nil) != (cfg.JobPublisher == nil) {
		return nil, fmt.Errorf("workexecution: job result outbox and publisher must be configured together")
	}
	if cfg.Store == nil {
		return nil, fmt.Errorf("workexecution: store is required")
	}
	if cfg.Messages == nil {
		return nil, fmt.Errorf("workexecution: message authority is required")
	}
	if cfg.ReadConfig == nil {
		return nil, fmt.Errorf("workexecution: live config reader is required")
	}
	if cfg.Interval <= 0 {
		cfg.Interval = defaultInterval
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	serviceCtx, cancel := context.WithCancel(ctx)
	e := &Executor{jobResults: cfg.JobResults, jobPublisher: cfg.JobPublisher, store: cfg.Store, messages: cfg.Messages, endpoint: cfg.Endpoint,
		readConfig: cfg.ReadConfig, openProducer: cfg.OpenProducer, goalChildren: cfg.GoalChildren, log: cfg.Logger.With("module", string(seam.ModuleConversation), "component", "workexecution"),
		interval: cfg.Interval, ctx: serviceCtx, cancel: cancel, done: make(chan struct{}),
		backoff: make(map[string]retryState), sourceCursor: make(map[string]string),
		published: make(map[string]struct{})}
	e.log.Info("work executor started", "receipt", true, "endpoint_id", cfg.Endpoint.EndpointID, "page_size", pageSize, "max_sends_per_tick", maxSendsPerTick, "interval", cfg.Interval)
	go e.loop()
	return e, nil
}

// Close stops and joins this executor's reconciliation loop. The caller owns
// the subsequent MessageAuthority/provider shutdown ordering.
func (e *Executor) Close() {
	if e == nil {
		return
	}
	e.close.Do(func() {
		e.cancel()
		<-e.done
		e.reconcileMu.Lock()
		e.reconcileMu.Unlock()
		e.log.Info("work executor stopped", "receipt", true, "endpoint_id", e.endpoint.EndpointID)
	})
}

func (e *Executor) loop() {
	defer close(e.done)
	e.reconcileMu.Lock()
	e.deliverRestartedChildren(e.ctx)
	e.reconcileMu.Unlock()
	for {
		select {
		case <-e.ctx.Done():
			return
		case <-time.After(e.interval):
			e.tick()
		}
	}
}

// Tick performs one bounded scan. It is exported for host diagnostics and
// deterministic checks; the background loop is the normal production caller.
func (e *Executor) Tick(ctx context.Context) error {
	if ctx == nil {
		ctx = e.ctx
	}
	e.reconcileMu.Lock()
	defer e.reconcileMu.Unlock()
	if err := e.ctx.Err(); err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(e.ctx, cancel)
	defer func() { stop(); cancel() }()
	return e.reconcile(runCtx)
}

func (e *Executor) tick() {
	if err := e.Tick(e.ctx); err != nil && !errors.Is(err, context.Canceled) {
		e.notes.Fail(e.log, slog.LevelError, "tick", boundedError(err), "reconcile failed", "effect", "work results and enrolled work wait; retried each interval", "cause", boundedError(err))
	} else if err == nil {
		e.notes.Recover(e.log, "tick", "reconcile recovered")
	}
}

func (e *Executor) reconcile(ctx context.Context) (err error) {
	// Every producer shares the conversation inbox. Wake origins retain source
	// provenance; this executor never turns them into separate provider calls.
	defer func() {
		if resumeErr := e.messages.ResumePendingInbox(ctx, e.endpoint); resumeErr != nil {
			err = errors.Join(err, at("resume_pending_inbox", resumeErr))
		}
	}()
	e.mu.Lock()
	after := e.cursor
	e.mu.Unlock()
	page, err := e.store.ListWorkExecutions(ctx, after, pageSize)
	if err != nil {
		return at("list_enrolled_work", err)
	}
	if !page.HasMore {
		e.mu.Lock()
		e.cursor = 0
		e.mu.Unlock()
	} else {
		e.mu.Lock()
		e.cursor = page.ThroughSequence
		e.mu.Unlock()
	}
	snapshot, err := e.readConfig(ctx)
	if err != nil {
		return at("read_live_config", err)
	}
	if err := e.reconcileJobResults(ctx, snapshot.Revision); err != nil {
		e.notes.Fail(e.log, slog.LevelWarn, "job_results", boundedError(err), "job result reconciliation held", "effect", "job results not delivered this pass", "cause", boundedError(err))
	}
	sends := 0
	for _, enrollment := range page.Entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.delayed(enrollment.Command.WorkOriginID) {
			continue
		}
		n, err := e.reconcileOne(ctx, enrollment, snapshot.Revision, sends < maxSendsPerTick)
		if err != nil {
			if e.parkMissingParent(ctx, enrollment, err) {
				continue
			}
			e.hold(enrollment.Command.WorkOriginID, err)
			e.log.Warn("enrollment held", "work_origin_id", safeID(enrollment.Command.WorkOriginID), "cause", boundedError(err), "effect", "enrolled work not advanced; retried with backoff")
			continue
		}
		if n {
			sends++
		}
		e.clearHold(enrollment.Command.WorkOriginID)
		e.mu.Lock()
		delete(e.parked, string(enrollment.Command.WorkOriginID))
		e.mu.Unlock()
	}
	return nil
}

// parkMissingParent settles enrolled work whose parent conversation cannot be read in the active
// folder (archived, or deleted) instead of holding it with a WARN every retry. The work waits quietly
// (one receipt per origin, a one-minute recheck) and resumes by itself if the conversation comes back.
func (e *Executor) parkMissingParent(ctx context.Context, enrollment seam.WorkExecutionEnrollment, err error) bool {
	if stage := errorStage(err); !conversationMissing(err) || (stage != "read_parent_coordinate" && stage != "open_producer") {
		return false
	}
	origin := enrollment.Command.WorkOriginID
	e.hold(origin, err)
	waiting := e.store.ChildOriginWaiting(origin)
	if waiting == 0 {
		// Everything this child had to deliver reached its parent before the conversation left the active
		// folder: nothing is owed, so nothing is logged.
		return true
	}
	e.mu.Lock()
	_, seen := e.parked[string(origin)]
	if !seen {
		if len(e.parked) >= maxCacheEntries {
			e.parked = make(map[string]struct{})
		}
		e.parked[string(origin)] = struct{}{}
	}
	e.mu.Unlock()
	if !seen {
		state := "gone"
		if _, historicalErr := e.store.ReadHistoricalConversationCoordinate(ctx, enrollment.Producer.ConversationID); historicalErr == nil {
			state = "archived"
		}
		e.log.Info("enrolled work parked: its parent conversation is not active", "receipt", true, "work_origin_id", safeID(origin),
			"parent_conversation_id", safeID(enrollment.Producer.ConversationID), "parent_state", state, "waiting", waiting,
			"cause", boundedError(err),
			"effect", "nothing is delivered to it; rechecked about once a minute (a few in-memory reads and one file lookup) and resumes if the conversation is active again")
	}
	return true
}

func (e *Executor) reconcileOne(ctx context.Context, enrollment seam.WorkExecutionEnrollment, liveRevision uint64, allowSend bool) (bool, error) {
	if enrollment.OriginKind != "child" {
		return false, nil
	}
	var producer *conversation.WorkProducer
	var err error
	if e.openProducer != nil {
		producer, err = e.openProducer(ctx, e.ctx, enrollment.Producer)
	} else if enrollment.Producer.Kind == conversation.MessageWorkProducerKind {
		producer, _, _, err = e.store.OpenMessageWorkProducer(ctx, e.ctx, enrollment.Producer.ResourceID)
	} else {
		return false, protocol("producer_kind_unknown")
	}
	if err != nil {
		return false, at("open_producer", err)
	}
	if producer == nil {
		return false, protocol("producer_factory_empty")
	}
	snapshot, err := e.store.ReadWorkExecution(ctx, producer, enrollment.Command.WorkOriginID)
	if err != nil {
		return false, at("read_execution", err)
	}
	successorReady := snapshot.Invocation != nil && snapshot.RolloverCommandID != "" && snapshot.CurrentTarget.ConversationID != snapshot.Invocation.Command.Target.ConversationID
	if err := e.captureAndPublish(ctx, producer, enrollment, liveRevision); err != nil {
		return false, err
	}
	if snapshot.RolloverPending {
		return false, nil
	}
	if snapshot.Stop != nil || snapshot.OperatorStop != nil || (snapshot.Invocation != nil && !successorReady) || !allowSend {
		return false, nil
	}
	plan, err := e.plan(ctx, producer, enrollment, snapshot, liveRevision)
	if err != nil {
		return false, err
	}
	if plan == nil {
		return false, nil
	}
	admission, err := e.store.NewWorkDispatch(producer, e.endpoint, *plan)
	if err != nil {
		return false, at("build_work_dispatch", err)
	}
	result, err := e.messages.SendWork(ctx, admission, discardSink{})
	if err != nil {
		return false, at("send_work", err)
	}
	e.log.Info("work send observed", "receipt", true, "work_origin_id", safeID(enrollment.Command.WorkOriginID), "command_id", safeID(plan.CommandID), "conversation_id", safeID(plan.Target.ConversationID), "config_revision", plan.ExpectedConfigRevision, "accepted_state", result.Accepted.State)
	return true, nil
}
