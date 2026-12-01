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
	first  time.Time
	tries  int
	warned bool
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

// hold backs a run off after a failed stage and reports the hold once per reason.
// It reports whether the hold was recorded: a stage cut short by the
// service closing is not a hold, and the run is passed again on restart.
func (s *Service) hold(run seam.OpaqueID, state, stage string, err error, elapsed time.Duration) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	reason := stage + ":" + causeKey(err)
	prior := s.holds[run]
	now := time.Now()
	tries, first, warned := 1, now, false
	if prior.reason == reason {
		tries, first, warned = prior.tries+1, prior.first, prior.warned
		if first.IsZero() {
			first = now
		}
	}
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
		s.cfg.Logger.Log(context.Background(), level, "DAG run parked: its parent conversation no longer exists", "receipt", true, "run_id", run, "run_state", state, "hold_reason", reason, causeAttr(err),
			"effect", "the run is not advanced or reconciled")
	} else {
		attrs := []any{"run_id", run, "hold_reason", reason, "stage", stage, causeAttr(err), "elapsed", elapsed, "retry_in", delay,
			"effect", "this run was not advanced at the " + stage + " step; it is tried again after retry_in, other runs continue"}
		if tries >= 3 || now.Sub(first) >= 30*time.Second {
			if !warned {
				s.cfg.Logger.Warn("DAG reconciliation held", attrs...)
			}
			warned = true
		} else {
			s.cfg.Logger.Debug("DAG reconciliation held", append(attrs, "consecutive_attempts", tries, "outage_ms", now.Sub(first).Milliseconds())...)
		}
	}
	if len(s.holds) >= 4096 {
		clear(s.holds)
	}
	s.holds[run] = holdState{reason: reason, until: now.Add(delay), delay: delay, first: first, tries: tries, warned: warned,
		parked: errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing}
	return true
}

func (s *Service) recoverHold(run seam.OpaqueID) {
	prior, ok := s.holds[run]
	if !ok {
		return
	}
	delete(s.holds, run)
	if prior.warned {
		s.cfg.Logger.Info("DAG reconciliation recovered", "receipt", true, "recovered", true, "run_id", run,
			"prior_hold_reason", prior.reason, "failed_attempts", prior.tries, "outage_ms", time.Since(prior.first).Milliseconds())
	}
}

var _ seam.DAGControl = (*Service)(nil)

func terminalRunState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}
