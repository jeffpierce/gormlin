// Package dagcontrol drives durable DAG intent through existing child authorities.
package dagcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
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
	cfg          Config
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	wake         chan struct{}
	once         sync.Once
	cursor       int64
	holds        map[seam.OpaqueID]holdState
	evidenceDone <-chan struct{}
	scanFailing  diag.Transition // the current discovery failure episode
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
	s := &Service{cfg: cfg, ctx: lifetime, cancel: cancel, done: make(chan struct{}), wake: make(chan struct{}, 1), holds: make(map[seam.OpaqueID]holdState)}
	s.evidenceDone = startRunEvidenceRefresh(lifetime, cfg.Store.ScanRuns, cfg.RefreshRunEvidence, cfg.Logger)
	go s.loop()
	return s, nil
}
func (s *Service) Close() {
	if s != nil {
		s.once.Do(func() {
			s.cancel()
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
		ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
		// Cancel reconciliation is independent of admission backoff.
		stage := "cancel_reconcile"
		err = s.cancelPending(ctx, run.RunID)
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
			s.hold(run.RunID, string(run.State), stage, err)
		} else if !time.Now().Before(state.until) {
			delete(s.holds, run.RunID)
		}
	}
}
func (s *Service) hold(run seam.OpaqueID, state, stage string, err error) {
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
		s.cfg.Logger.Warn("DAG reconciliation held", "run_id", run, "cause", reason, "effect", "run not advanced; retrying")
	}
	if len(s.holds) >= 4096 {
		clear(s.holds)
	}
	s.holds[run] = holdState{reason: reason, until: time.Now().Add(delay), delay: delay}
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
	for _, c := range pending {
		producer, _, err := s.cfg.Store.OpenWorkProducer(ctx, s.ctx, c.RunID)
		if err != nil {
			return err
		}
		sum := sha256.Sum256([]byte("gormlin.dag.stop.v1:" + string(c.AttemptID)))
		stopped, err := s.cfg.Conversations.StopChildWork(ctx, producer, seam.ChildStopCommand{CommandID: seam.OpaqueID(hex.EncodeToString(sum[:])), ChildWorkOriginID: c.WorkOriginID, ProducerRevision: 1})
		if err != nil {
			return err
		}
		response := "stopped_before_admission"
		var operation seam.OpaqueID
		if stopped.Disposition == "cancel_requested" || stopped.Disposition == "already_finished" {
			if stopped.Invocation == nil {
				return fmt.Errorf("dagcontrol: missing retained invocation")
			}
			operation = stopped.Invocation.Accepted.OperationID
			outcome, cancelErr := s.cfg.Messages.Cancel(ctx, operation)
			if cancelErr != nil {
				return cancelErr
			}
			response = string(outcome)
		} else if stopped.Disposition != "stopped" {
			return fmt.Errorf("dagcontrol: unqualified stop disposition")
		}
		if err = s.cfg.Store.RecordCancelResponse(ctx, c.RunID, c.AttemptID, c.CommandID, response); err != nil {
			return err
		}
		s.cfg.Logger.Info("DAG cancellation request observed", "receipt", true, "run_id", c.RunID, "task_id", c.TaskID, "attempt_id", c.AttemptID, "work_origin_id", c.WorkOriginID, "operation_id", operation, "request_response", response)
	}
	return nil
}

var _ seam.DAGControl = (*Service)(nil)

func terminalRunState(state string) bool {
	switch state {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}
