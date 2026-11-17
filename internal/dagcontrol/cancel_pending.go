package dagcontrol

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/dag"
)

// recoverPendingCancel schedules a bounded worker independently of the catalog
// scan: an uncertain run write can make that scan unavailable. When every
// worker is busy the request is kept and the next worker to finish runs it
// (cancel_workers.go); no timer re-runs the pass for it.
func (s *Service) recoverPendingCancel() {
	err := s.scheduleCancelRecovery()
	switch {
	case err == nil || s.ctx.Err() != nil:
	case errors.Is(err, errCancelWorkerCapacity):
		s.cfg.Logger.Debug("DAG cancellation recovery waits for a worker", "cause", "worker_capacity",
			"effect", "it starts when a cancellation worker finishes its current action")
	default:
		s.cancelRecoverFailing.Fail(s.cfg.Logger, slog.LevelWarn, "cancel_worker", cause(err),
			"DAG cancellation recovery could not start", "cause", cause(err),
			"effect", "pending actions, if any, are retried at backoff")
		s.book.armCancelRetry()
	}
}

// runPendingCancel claims one exact action. The cursor advances past held
// rows, so a lost callback cannot hide a later unrelated cancellation. It runs
// under the service's lifetime; no deadline cuts an action short.
func (s *Service) runPendingCancel() {
	ctx := s.ctx
	s.cancelCursorMu.Lock()
	actions, next, err := s.cfg.Store.ClaimPendingCancelActions(ctx, s.cancelCursor, 1)
	if err == nil {
		s.cancelCursor = next
	}
	s.cancelCursorMu.Unlock()
	report := true
	var work dag.CancelWork
	if err == nil {
		if len(actions) != 0 {
			func() {
				defer actions[0].ReleaseClaim()
				initial, snapshotErr := actions[0].Snapshot()
				if snapshotErr != nil {
					err = snapshotErr
					return
				}
				work = initial.Work
				err = s.driveCancelAction(ctx, actions[0])
				var pending *cancelActionUnconfirmed
				if errors.As(err, &pending) {
					var reportErr error
					report, reportErr = actions[0].ReportUnconfirmed(pending.phase)
					if reportErr != nil {
						err = errors.Join(err, reportErr)
						report = true
					}
				}
			}()
		}
	}
	if err != nil {
		if s.ctx.Err() == nil {
			// The action stays pending; nothing else changes when it can progress, so it is retried at backoff.
			s.book.armCancelRetry()
		}
		if !report {
			return
		}
		var pending *cancelActionUnconfirmed
		phase := "claim_or_retry"
		if errors.As(err, &pending) {
			phase = string(pending.phase)
		}
		c := cause(err)
		key := c + ":" + phase + ":" + string(work.RunID) + ":" + string(work.CommandID)
		s.cancelRecoverFailing.Fail(s.cfg.Logger, slog.LevelWarn, "cancel_recovery", key,
			"DAG cancellation remains unconfirmed", "cause", c, "phase", phase,
			"run_id", work.RunID, "command_id", work.CommandID, "attempt_id", work.AttemptID, "work_origin_id", work.WorkOriginID,
			"effect", "the original action remains pending; other runs are still scanned")
		return
	}
	s.cancelRecoverFailing.Recover(s.cfg.Logger, "cancel_recovery", "DAG cancellation claim scan is available")
	if work.RunID != "" {
		// One action was driven to its end; another may be pending behind it.
		s.signal("cancel_progress", false)
		return
	}
	s.book.disarmCancel()
}

type cancelActionUnconfirmed struct{ phase dag.CancelActionPhase }

func (e *cancelActionUnconfirmed) Error() string {
	return fmt.Sprintf("dagcontrol: cancellation outcome is unconfirmed at %s", e.phase)
}

// driveCancelAction resumes only phases whose prior call returned qualified
// evidence. An entered phase without a return is never invoked a second time.
func (s *Service) driveCancelAction(ctx context.Context, action *dag.CancelAction) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		snapshot, err := action.Snapshot()
		if err != nil {
			return err
		}
		if snapshot.ProducerBound && snapshot.Phase != dag.CancelActionRecordReturned {
			owned, ownerErr := action.OwnedBy(s.producerOwner)
			if ownerErr != nil {
				return ownerErr
			}
			if !owned {
				return &cancelActionUnconfirmed{phase: snapshot.Phase}
			}
		}
		switch snapshot.Phase {
		case dag.CancelActionReady:
			if snapshot.ProducerBound && !snapshot.ProducerAvailable {
				return &cancelActionUnconfirmed{phase: snapshot.Phase}
			}
			if snapshot.Producer == nil {
				if snapshot.ProducerBound {
					return &cancelActionUnconfirmed{phase: snapshot.Phase}
				}
				producer, identity, openErr := s.cfg.Store.OpenWorkProducer(ctx, s.ctx, snapshot.Work.RunID)
				if openErr != nil {
					return errors.Join(openErr, action.FinishNoEffect())
				}
				if err = action.BindProducer(producer, identity, s.producerOwner); err != nil {
					return errors.Join(err, action.FinishNoEffect())
				}
				continue
			}
			if err = action.BeginStop(); err != nil {
				return err
			}
			reply, stopErr := s.cfg.Conversations.StopChildWork(ctx, snapshot.Producer, snapshot.StopCommand)
			if err = action.FinishStop(reply, stopErr); err != nil {
				return err
			}
		case dag.CancelActionStopReturned:
			if snapshot.StopDisposition == "stopped" {
				if !snapshot.ProducerAvailable {
					return &cancelActionUnconfirmed{phase: snapshot.Phase}
				}
				if err = action.BeginCapture(); err != nil {
					return err
				}
				observation, captureErr := s.cfg.Conversations.CaptureChildResult(ctx, snapshot.Producer, snapshot.CaptureCommand)
				if err = action.FinishCapture(observation, captureErr); err != nil {
					return err
				}
			} else {
				if err = action.BeginMessageCancel(); err != nil {
					return err
				}
				outcome, cancelErr := s.cfg.Messages.Cancel(ctx, snapshot.OperationID)
				if err = action.FinishMessageCancel(outcome, cancelErr); err != nil {
					return err
				}
			}
		case dag.CancelActionMessageReturned, dag.CancelActionCaptureReturned:
			if err = action.BeginRecord(); err != nil {
				return err
			}
			w := snapshot.Work
			recordErr := s.cfg.Store.RecordCancelResponse(ctx, w.RunID, w.AttemptID, w.CommandID, snapshot.Response)
			if err = action.FinishRecord(recordErr); err != nil {
				return err
			}
			s.cfg.Logger.Info("DAG cancellation request observed", "receipt", true, "run_id", w.RunID, "task_id", w.TaskID,
				"attempt_id", w.AttemptID, "work_origin_id", w.WorkOriginID, "operation_id", snapshot.OperationID, "request_response", snapshot.Response)
			return nil
		case dag.CancelActionRecordReturned:
			// A peer Store may still have a stale pending projection. Preserve the
			// exact completed action until shared projection ownership can retire it.
			return nil
		default:
			return &cancelActionUnconfirmed{phase: snapshot.Phase}
		}
	}
}
