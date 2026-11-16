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

	restartDone chan struct{}

	mu           sync.Mutex
	cursor       int64
	backoff      map[string]retryState
	parked       map[string]struct{}
	sourceCursor map[string]string
	published    map[string]struct{}
	enrollHolds  map[string]*enrollHold
	reconcileMu  sync.Mutex
	restart      restartBacklog // owned by the restart settler goroutine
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
		restartDone: make(chan struct{}),
		backoff:     make(map[string]retryState), sourceCursor: make(map[string]string),
		published: make(map[string]struct{}), parked: make(map[string]struct{}), enrollHolds: make(map[string]*enrollHold)}
	e.log.Info("work executor started", "receipt", true, "endpoint_id", cfg.Endpoint.EndpointID, "page_size", pageSize, "max_sends_per_tick", maxSendsPerTick, "interval", cfg.Interval)
	go e.settleRestartedChildren()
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
		<-e.restartDone
		e.reconcileMu.Lock()
		e.reconcileMu.Unlock()
		e.log.Info("work executor stopped", "receipt", true, "endpoint_id", e.endpoint.EndpointID)
	})
}

func (e *Executor) loop() {
	defer close(e.done)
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
