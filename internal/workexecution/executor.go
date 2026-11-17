package workexecution

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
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
	// SubscribeConfig tells the executor of a configuration change: held work may now be admissible.
	SubscribeConfig func(func(config.Snapshot)) (unsubscribe func())
	// JobFileChanges tells the restart settler that a job file was written (its retained history moved).
	JobFileChanges func(func(kind string)) (stop func())
	// Ready, when set, holds the first (catch-up) pass until the host is published.
	Ready  <-chan struct{}
	Logger *slog.Logger
	// Interval is the shortest wait of the boot-only restart settler between attempts.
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
	ready  <-chan struct{}

	restartDone chan struct{}
	historyWake chan struct{} // the retained history moved; read by the restart settler (restart_backlog.go)

	wake        wakeBook     // what a pass is owed, and the channel that wakes the loop (executor_wake.go)
	retry       retryBook    // job-result and inbox retries armed for a known time (executor_retry.go)
	passes      atomic.Int64 // passes run by the loop, for diagnostics and checks
	unsubscribe []func()

	mu           sync.Mutex
	cursor       int64
	sweepGen     uint64    // the change count when the current sweep of enrolled work started
	firedThrough time.Time // backoffs due at or before this time have already woken a pass
	backoff      map[string]retryState
	parked       map[string]bool // origins whose parent conversation is not active; true once logged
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

// New starts the event-driven reconciliation goroutine. It runs one catch-up
// pass once the host is ready (changes made while Gormlin was closed have no
// event) and afterwards only when a producer reports a change or a retry it
// armed is due.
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
		interval: cfg.Interval, ctx: serviceCtx, cancel: cancel, done: make(chan struct{}), ready: cfg.Ready,
		restartDone: make(chan struct{}), historyWake: make(chan struct{}, 1),
		backoff: make(map[string]retryState), sourceCursor: make(map[string]string),
		published: make(map[string]struct{}), parked: make(map[string]bool), enrollHolds: make(map[string]*enrollHold)}
	e.wake.init()
	sources := e.subscribe(cfg)
	e.log.Info("work executor started", "receipt", true, "endpoint_id", cfg.Endpoint.EndpointID, "page_size", pageSize, "max_sends_per_tick", maxSendsPerTick,
		"mode", "event-driven", "wakes_on", strings.Join(sources, ", "), "catch_up", "one pass when the host is published")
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
		for _, stop := range e.unsubscribe {
			stop()
		}
		e.cancel()
		<-e.done
		<-e.restartDone
		e.reconcileMu.Lock()
		e.reconcileMu.Unlock()
		e.log.Info("work executor stopped", "receipt", true, "endpoint_id", e.endpoint.EndpointID)
	})
}

// Passes is how many passes the event loop has run, for diagnostics: it moves only when a change was
// reported or an armed retry came due.
func (e *Executor) Passes() int64 { return e.passes.Load() }

// Tick performs one full pass: every step, whatever is owed. It is exported
// for host diagnostics and deterministic checks; the event loop is the normal
// production caller and runs only the steps a change made owed.
func (e *Executor) Tick(ctx context.Context) error {
	return e.runPass(ctx, allSteps())
}

func (e *Executor) runPass(ctx context.Context, steps owed) error {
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
	return e.reconcile(runCtx, steps)
}

// tick runs one owed pass and reports its outcome. A pass that lost an
// ownership race (another owner took the same admission and does the work)
// is reported at DEBUG; a pass that leaves work undelivered is an ERROR, once
// per cause.
func (e *Executor) tick(steps owed) {
	err := e.runPass(e.ctx, steps)
	switch {
	case err == nil:
		e.notes.Recover(e.log, "tick", "reconcile recovered")
	case errors.Is(err, context.Canceled):
	case message.OwnerRaceOnly(err):
		e.log.Debug("reconcile pass left an admission to its current owner", "cause", boundedError(err))
	default:
		e.notes.Fail(e.log, slog.LevelError, "tick", boundedError(err), "reconcile failed", "effect", "work results and enrolled work wait; retried when the cause is due or a change arrives", "cause", boundedError(err))
	}
}
