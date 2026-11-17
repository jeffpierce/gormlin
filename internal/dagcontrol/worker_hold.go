package dagcontrol

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) RuleHold(ctx context.Context, command seam.DAGHoldRulingCommand) (seam.DAGHoldMutation, error) {
	if err := s.ctx.Err(); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	out, err := s.cfg.Store.RuleHold(ctx, command)
	if err == nil && out.Applied {
		s.notify()
		s.waiters.wake()
	}
	return out, err
}

// WaitForRuling remains on the original tool context. Once the hold is durable,
// temporary store failure cannot become permission to continue the worker.
func (s *Service) WaitForRuling(ctx context.Context, actor seam.DAGWorkerIdentity, request seam.DAGHoldRequest) (seam.DAGHoldWaitReply, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Service shutdown must cancel the accepted operation before returning a
	// tool error; cancelling only this child context could let a provider resume.
	stop := context.AfterFunc(s.ctx, func() {
		_, _ = s.cfg.Messages.Cancel(context.Background(), actor.OperationID)
		cancel()
	})
	defer stop()
	// Watch before the hold is read, so a ruling written between the read and the wait still wakes it.
	changed, stopWatch := s.waiters.watch()
	defer stopWatch()
	hold, err := s.beginWorkerHold(ctx, actor, request)
	if err != nil {
		return seam.DAGHoldWaitReply{}, err
	}
	s.notify()
	holdID := hold.HoldID
	started := time.Now()
	log := s.cfg.Logger.With("operation_id", actor.OperationID, "tool_call_id", actor.ToolCallID,
		"run_id", hold.RunID, "task_id", hold.TaskID, "attempt_id", hold.AttemptID, "hold_id", hold.HoldID)
	log.Info("DAG worker awaiting operator", "receipt", true, "hold_generation", hold.Generation)
	timer := time.NewTimer(0)
	defer timer.Stop()
	lastCause := ""
	lastWarning := time.Time{}
	for {
		select {
		case <-ctx.Done():
			log.Info("DAG worker wait ended by context", "receipt", true, "wait_ms", time.Since(started).Milliseconds(), "cause", cause(ctx.Err()))
			s.notify()
			return seam.DAGHoldWaitReply{}, ctx.Err()
		case <-timer.C:
		case <-changed:
		}
		hold, err = s.cfg.Store.ReadWorkerHold(ctx, actor, holdID)
		if err == nil && (hold.State == "ruled" || hold.State == "released") {
			var reply seam.DAGHoldWaitReply
			var received bool
			reply, received, err = s.cfg.Store.ReceiveHoldRuling(ctx, actor, hold.HoldID, hold.Generation)
			if err == nil && received {
				log.Info("DAG ruling received by exact worker", "receipt", true,
					"hold_generation", reply.HoldGeneration, "ruling_id", reply.Ruling.RulingID,
					"ruling_receipt_id", reply.Ruling.ReceiptID, "wait_ms", time.Since(started).Milliseconds())
				s.notify()
				return reply, nil
			}
		}
		if err != nil && ctx.Err() == nil {
			currentCause := cause(err)
			if currentCause != lastCause || time.Since(lastWarning) >= time.Minute {
				log.Warn("DAG ruling read unavailable; worker remains held", "cause", currentCause, "effect", "worker waits for a ruling; the read is retried in a second")
				lastCause, lastWarning = currentCause, time.Now()
			}
			timer.Reset(time.Second) // a failed read has no event; it is retried once at its time
		} else {
			lastCause = ""
			if s.cfg.RunChanges == nil {
				// Without a run-change source (a service built without its host) the hold is re-read on a
				// short timer; the host always configures the source, so a waiting worker is woken by the write.
				timer.Reset(250 * time.Millisecond)
			}
		}
	}
}

var _ seam.DAGHoldControl = (*Service)(nil)
var _ seam.DAGWorkerHolds = (*Service)(nil)
