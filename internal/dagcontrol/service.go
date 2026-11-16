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

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Config struct {
	Store              *dag.Store
	Conversations      *conversation.Store
	Messages           *message.Authority
	Logger             *slog.Logger
	RefreshRunEvidence func(context.Context, seam.OpaqueID) error
}
type Service struct {
	cfg                  Config
	ctx                  context.Context
	cancel               context.CancelFunc
	producerOwner        *dag.CancelActionProducerOwner
	done                 chan struct{}
	wake                 chan struct{}
	once                 sync.Once
	cursor               int64
	cancelCursorMu       sync.Mutex
	cancelCursor         string
	cancelWorkers        atomic.Int32
	holds                map[seam.OpaqueID]holdState
	settled              map[seam.OpaqueID]int64 // finished runs passed at this revision
	evidenceDone         <-chan struct{}
	scanFailing          diag.Transition // the current discovery failure episode
	cancelRecoverFailing diag.Transition
}
type holdState struct {
	reason string
	until  time.Time
	delay  time.Duration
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
	s := &Service{cfg: cfg, ctx: lifetime, cancel: cancel, producerOwner: dag.NewCancelActionProducerOwner(), done: make(chan struct{}), wake: make(chan struct{}, 1), holds: make(map[seam.OpaqueID]holdState)}
	s.evidenceDone = startRunEvidenceRefresh(lifetime, cfg.Store.ScanRuns, cfg.RefreshRunEvidence, cfg.Logger)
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
			s.cancel()
			s.producerOwner.Close()
			<-s.done
			if s.evidenceDone != nil {
				<-s.evidenceDone
			}
		})
	}
}
func (s *Service) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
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
	out, err := s.cfg.Store.ControlDAG(ctx, c)
	if err == nil {
		s.notify()
	}
	return out, err
}
func (s *Service) loop() {
	defer close(s.done)
	timer := time.NewTicker(time.Second)
	defer timer.Stop()
	s.cfg.Logger.Info("DAG executor started", "receipt", true, "runs_per_scan", 25, "admissions_per_scan", 2)
	for {
		select {
		case <-s.ctx.Done():
			s.cfg.Logger.Info("DAG executor stopped", "receipt", true)
			return
		case <-timer.C:
		case <-s.wake:
		}
		s.tick()
	}
}
func (s *Service) tick() {
	s.recoverPendingCancel()
	runs, more, err := s.cfg.Store.ScanRuns(s.ctx, s.cursor, 25)
	if err != nil {
		c := cause(err)
		s.scanFailing.Fail(s.cfg.Logger, slog.LevelWarn, "scan", c, "DAG discovery unavailable", "cause", c, "effect", "no runs are advanced until the scan recovers")
		return
	}
	s.scanFailing.Recover(s.cfg.Logger, "scan", "DAG discovery recovered")
	if more && len(runs) > 0 {
		s.cursor = runs[len(runs)-1].Sequence
	} else {
		s.cursor = 0
	}
	remaining := 2
	for _, run := range runs {
		if s.ctx.Err() != nil {
			return
		}
		if s.settledRun(run) {
			continue
		}
		// Stop reaches already retained workers before any fallible admission
		// repair. Repair cannot suppress cancellation or consume its deadline.
		cancelCtx, stopCancel := context.WithTimeout(s.ctx, 10*time.Second)
		cancelErr := s.cancelPending(cancelCtx, run.RunID)
		stopCancel()
		started := time.Now()
		ctx, cancel := context.WithTimeout(s.ctx, runPassBudget)
		recoveryErr := s.cfg.Store.RecoverAdmissions(ctx, run.RunID)
		stage := ""
		if cancelErr != nil {
			stage = "cancel_reconcile:" + cause(cancelErr)
		}
		if recoveryErr != nil {
			if stage != "" {
				stage += ";"
			}
			stage += "admission_recovery:" + cause(recoveryErr)
		}
		err = errors.Join(cancelErr, recoveryErr)
		if err == nil {
			stage = "source_reconcile"
			err = s.cfg.Store.Reconcile(ctx, run.RunID)
		}
		state := s.holds[run.RunID]
		if err == nil && remaining > 0 && !time.Now().Before(state.until) {
			var n int
			stage = "dependency_admission"
			n, err = s.cfg.Store.Advance(ctx, run.RunID, remaining)
			remaining -= n
		}
		cancel()
		if err != nil {
			s.hold(run.RunID, string(run.State), stage, err, time.Since(started))
		} else if s.noteSettled(run); !time.Now().Before(state.until) {
			delete(s.holds, run.RunID)
		}
	}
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
		s.cfg.Logger.Warn("DAG reconciliation held", "run_id", run, "cause", reason, "detail", causeDetail(err), "elapsed", elapsed, "effect", "run not advanced; retrying")
	}
	if len(s.holds) >= 4096 {
		clear(s.holds)
	}
	s.holds[run] = holdState{reason: reason, until: time.Now().Add(delay), delay: delay}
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
func (s *Service) cancelPending(ctx context.Context, run seam.OpaqueID) error {
	pending, err := s.cfg.Store.PendingCancels(ctx, run)
	if err != nil {
		return err
	}
	var firstErr error
	needsWork := false
	for _, c := range pending {
		action, actionErr := s.cfg.Store.BeginCancelAction(ctx, c)
		needsActionWork := actionErr != nil
		if actionErr == nil {
			func() {
				defer func() {
					if releaseErr := action.ReleaseClaim(); releaseErr != nil {
						needsActionWork = true
						actionErr = errors.Join(actionErr, releaseErr)
					}
				}()
				var snapshot dag.CancelActionSnapshot
				snapshot, actionErr = action.Snapshot()
				if actionErr == nil {
					actionErr = &cancelActionUnconfirmed{phase: snapshot.Phase}
					needsActionWork = snapshot.Phase != dag.CancelActionRecordReturned
				} else {
					needsActionWork = true
				}
			}()
		}
		if actionErr != nil && firstErr == nil {
			firstErr = actionErr
		}
		needsWork = needsWork || needsActionWork
	}
	if needsWork {
		if err := s.scheduleCancelRecovery(); err != nil {
			firstErr = errors.Join(firstErr, err)
		}
	}
	return firstErr
}

// A missing partial origin must not prevent Stop reaching other live workers.
func (s *Service) cancelOne(ctx context.Context, c dag.CancelWork) error {
	action, err := s.cfg.Store.BeginCancelAction(ctx, c)
	if err != nil {
		return err
	}
	defer action.ReleaseClaim()
	return s.driveCancelAction(ctx, action)
}

var _ seam.DAGControl = (*Service)(nil)

func terminalRunState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}
