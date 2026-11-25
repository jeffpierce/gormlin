// Package dagcontrol drives durable DAG intent through existing child authorities.
package dagcontrol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Config struct {
	Store         *dag.Store
	Conversations *conversation.Store
	Messages      interface {
		Cancel(context.Context, seam.OpaqueID) (seam.CancelOutcome, error)
	}
	// MessageRegistryReady is false only before this process can admit any
	// message operation. Cold control then saves the same run fence directly.
	MessageRegistryReady func() bool
	Logger               *slog.Logger
	RefreshRunEvidence   func(context.Context, seam.OpaqueID) (RunEvidenceOutcome, error)
	// AwaitEvidenceSources, when set, is called before every evidence sweep and returns once the retained history a
	// refresh reads is in memory (run_evidence_wait.go).
	AwaitEvidenceSources runEvidenceAwait
	// RunChanges tells the service that a job file was written (a run, its holds, its results), by any writer.
	RunChanges func(func(kind string)) (stop func())
	// SubscribeConfig tells the service of a configuration change: a held run may now be admissible.
	SubscribeConfig func(func(config.Snapshot)) (unsubscribe func())
	// Ready, when set, holds the first (catch-up) pass until the host is published.
	Ready             <-chan struct{}
	MergeConflictWake *MergeConflictWakeConfig
}
type Service struct {
	cfg                  Config
	ctx                  context.Context
	cancel               context.CancelFunc
	done                 chan struct{}
	wake                 chan struct{}
	book                 passBook // why the loop was woken and what is armed (service_wake.go)
	passes               atomic.Int64
	mergeWakeSeen        bool // this paged sweep observed an owed merge wake
	mergeWakeStops       mergeWakeStopMarks
	mergeWakeHanded      map[seam.OpaqueID]string // last hand-off outcome logged per notification (tick goroutine only)
	mergeWakeOwed        atomic.Bool
	goalHeld             atomic.Bool // the last pass saw a task held for its goal: a goal write may release it (service_subscribe.go)
	unsubscribe          []func()
	once                 sync.Once
	cursor               int64
	sweepGen             uint64       // the change count when the current sweep of runs started
	flight               cancelFlight // stops in progress and the responses they got (cancel_deliver.go)
	sweeping             atomic.Bool  // the background sweep of saved cancels is running
	sweepAgain           atomic.Bool  // asked to go round again while it ran
	holds                map[seam.OpaqueID]holdState
	firedThrough         time.Time               // holds due at or before this time have already woken a pass
	settled              map[seam.OpaqueID]int64 // finished runs passed at this revision
	evidenceDone         <-chan struct{}
	evidenceWake         chan struct{}
	queuedRetries        queuedRetryFlights
	waiters              rulingWaiters   // workers waiting for a ruling, woken on a run write (worker_hold.go)
	scanFailing          diag.Transition // the current discovery failure episode
	cancelRecoverFailing diag.Transition
}
type holdState struct {
	reason string
	until  time.Time
	delay  time.Duration
	parked bool // its conversation no longer exists: it waits for one to come back, not for a timer
}

func New(ctx context.Context, cfg Config) (*Service, error) {
	if ctx == nil || cfg.Store == nil || cfg.Conversations == nil || cfg.Messages == nil {
		return nil, fmt.Errorf("dagcontrol: complete authority configuration required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	cfg.Logger = cfg.Logger.With("module", "conversation", "component", "dag")
	lifetime, cancel := context.WithCancel(ctx)
	s := &Service{cfg: cfg, ctx: lifetime, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), holds: make(map[seam.OpaqueID]holdState)}
	if cfg.RefreshRunEvidence != nil {
		s.evidenceWake = make(chan struct{}, 1)
	}
	s.subscribe()
	// An admitted attempt that never starts, and a task waiting out a transient provider failure, have no
	// event of their own: the store arms a timer per attempt and asks for one pass when it is due
	// (dag/dispatch_stall.go, dag/transient_retry_run.go).
	cfg.Store.SetDispatchStallWake(func() { s.signal("attempt_timer_due", true) })
	s.evidenceDone = startRunEvidenceRefresh(lifetime, cfg.Store.ScanRuns, cfg.RefreshRunEvidence, cfg.AwaitEvidenceSources, cfg.Logger, s.evidenceWake, cfg.Ready)
	go s.loop()
	return s, nil
}

// runPassBudget bounds one run's pass: recovering its admissions and
// reconciling its results. After a restart both read the saved conversation
// history, which on a large profile takes longer than ten seconds; a bound
// shorter than the read fails every pass and the run never advances.
const runPassBudget = 90 * time.Second

func (s *Service) Close() {
	if s != nil {
		s.once.Do(func() {
			for _, stop := range s.unsubscribe {
				stop()
			}
			s.cfg.Store.SetDispatchStallWake(nil)
			s.cancel()
			<-s.done
			s.queuedRetries.closeAndWait()
			if s.evidenceDone != nil {
				<-s.evidenceDone
			}
		})
	}
}

// notify reports an operator or worker control (a run created or controlled, a hold begun, ruled or ended).
func (s *Service) notify() { s.signal("control", true) }
func (s *Service) QueryDAG(ctx context.Context, q seam.DAGQuery) (seam.DAGSnapshot, error) {
	return s.cfg.Store.QueryDAG(ctx, q)
}
func (s *Service) CreateDAG(ctx context.Context, c seam.DAGCreateCommand) (seam.DAGMutation, error) {
	if s.ctx.Err() != nil {
		return seam.DAGMutation{}, s.ctx.Err()
	}
	out, err := s.cfg.Store.CreateDAG(ctx, c)
	if err == nil {
		s.notify()
	}
	return out, err
}
func (s *Service) ControlDAG(ctx context.Context, c seam.DAGTaskCommand) (seam.DAGMutation, error) {
	if s.ctx.Err() != nil {
		return seam.DAGMutation{}, s.ctx.Err()
	}
	arrived := time.Now()
	// Every record below carries receipt=true: the log handler drops an Info record of a module nobody
	// selected unless it is a receipt, which is how these lines went missing for agent tool calls.
	s.cfg.Logger.Info("DAG control arrived", "module", "dag", "receipt", true, "run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
		"from_agent", c.FromAgent, "expected_attempt_id", c.ExpectedAttemptID)
	stopping := c.Action == seam.DAGActionStopRun || c.Action == seam.DAGActionCancel
	var decision dag.StopDecision
	var err error
	if stopping {
		// Act first: ask the live children to stop, then save the fence (cancel_deliver.go).
		onQualified := func() {}
		if c.Action == seam.DAGActionStopRun && s.cfg.MergeConflictWake != nil {
			onQualified = func() { s.mergeWakeStops.mark(c.RunID, 1) }
		}
		if decision, err = s.actFirst(ctx, c, arrived, onQualified); err != nil {
			s.cfg.Logger.Info("DAG control refused before acting", "module", "dag", "receipt", true, "run_id", c.RunID, "task_id", c.TaskID, "action", c.Action,
				"command_id", c.CommandID, "cause", cause(err), "elapsed_ms", time.Since(arrived).Milliseconds(), "effect", "nothing was stopped")
			return seam.DAGMutation{}, err
		}
	}
	if c.Action == seam.DAGActionStopRun && s.cfg.MergeConflictWake != nil {
		defer func() {
			s.mergeWakeStops.mark(c.RunID, -1)
			if s.mergeWakeOwed.Load() {
				s.signal("merge_wake_run_stop_settled", true)
			}
		}()
	}
	var out seam.DAGMutation
	if stopping {
		out, err = s.cfg.Store.RecordStop(ctx, decision)
	} else if dag.PlainRetry(c) {
		out, err = s.cfg.Store.QueuePlainRetry(ctx, c)
	} else {
		out, err = s.cfg.Store.ControlDAG(ctx, c)
	}
	if err == nil {
		s.cfg.Logger.Info("DAG control recorded", "module", "dag", "receipt", true, "run_id", out.RunID, "task_id", out.TaskID, "attempt_id", out.AttemptID, "action", c.Action, "command_id", c.CommandID,
			"disposition", out.Disposition, "elapsed_ms", time.Since(arrived).Milliseconds())
		if out.Disposition == "retry_queued" {
			s.startQueuedRetry(dag.QueuedRetryKey{RunID: out.RunID, TaskID: out.TaskID, CommandID: out.CommandID})
		}
		s.notify()
	} else if stopping {
		s.cfg.Logger.Warn("DAG stop fence was not saved", "module", "dag", "run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
			"cause", cause(err), "elapsed_ms", time.Since(arrived).Milliseconds(), "effect", "repeat the control to retry saving the fence")
		s.notify()
	} else {
		s.cfg.Logger.Info("DAG control not recorded", "module", "dag", "receipt", true, "run_id", c.RunID, "task_id", c.TaskID, "action", c.Action, "command_id", c.CommandID,
			"cause", cause(err), "elapsed_ms", time.Since(arrived).Milliseconds())
	}
	return out, err
}
func (s *Service) hold(run seam.OpaqueID, state, stage string, err error, elapsed time.Duration) {
	if errors.Is(err, context.Canceled) {
		return
	}
	reason := stage + ":" + cause(err)
	prior := s.holds[run]
	delay := prior.delay * 2
	if delay < time.Second {
		delay = time.Second
	}
	if delay > time.Minute {
		delay = time.Minute
	}
	var typed seam.TypedError
	if prior.reason != reason && errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
		// The run's conversation is gone (deleted). A finished run owes nothing; an unfinished one cannot
		// advance. Either way this is a state to report once, not a degradation to warn about.
		level := slog.LevelInfo
		if terminalRunState(state) {
			level = slog.LevelDebug
		}
		s.cfg.Logger.Log(context.Background(), level, "DAG run parked: its parent conversation no longer exists", "receipt", true, "run_id", run, "run_state", state, "cause", reason,
			"effect", "the run is not advanced or reconciled")
	} else if prior.reason != reason {
		s.cfg.Logger.Warn("DAG reconciliation held", "run_id", run, "cause", reason, "stage", stage, "detail", causeDetail(err), "elapsed", elapsed, "retry_in", delay, "effect", "this run was not advanced at the "+stage+" step; it is tried again after retry_in, other runs continue")
	}
	if len(s.holds) >= 4096 {
		clear(s.holds)
	}
	s.holds[run] = holdState{reason: reason, until: time.Now().Add(delay), delay: delay, parked: errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing}
}

// causeDetail is the redacted underlying cause a typed error carries. It
// tells apart holds that share a code and type, such as a pass that ran out
// of time and a history that changed while it was read.
func causeDetail(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return typed.UnderlyingCause.Message
	}
	return ""
}
func cause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		return string(typed.Code) + ":" + typed.UnderlyingCause.Type
	}
	return fmt.Sprintf("%T", err)
}

var _ seam.DAGControl = (*Service)(nil)

func terminalRunState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}
