package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopTargetProducer belongs to one selection and one Store. target is copied
// before the proof is attached, so callers cannot retarget it.
type stopTargetProducer struct {
	store    *Store
	producer runProducerIdentity
	target   CancelWork
}

// OpenStopTargetProducer carries the exact admitted producer from selection.
// The conversation Store still proves the child and latest invocation. Its
// producer callback checks active placement and the same current attempt.
func (s *Store) OpenStopTargetProducer(ctx, lifetime context.Context, w CancelWork) (*conversation.WorkProducer, error) {
	if w.stopProducer == nil {
		p, _, err := s.OpenStopProducer(ctx, lifetime, w.RunID)
		return p, err
	}
	proof := w.stopProducer
	w.stopProducer = nil
	if proof.store != s || proof.target != w {
		return nil, invalid("producer_identity", "DAG stop target does not match its producer.")
	}
	return s.newWorkProducer(ctx, lifetime, proof.producer, func(ctx context.Context, id seam.OpaqueID, fn func(*runDoc) error) error {
		return s.readActiveStopRun(ctx, id, func(r *runDoc) error {
			task := r.task(w.TaskID)
			if task == nil || task.Current != w.AttemptID {
				return conflict("stop_attempt_superseded", "The selected DAG stop attempt is no longer current.")
			}
			attempt := r.currentAttempt(task)
			if attempt == nil || attempt.WorkOriginID != w.WorkOriginID {
				return conflict("stop_origin_changed", "The selected DAG stop origin changed.")
			}
			return fn(r)
		})
	}, "stop")
}

// OpenStopProducer resolves retained cleanup work for which there was no
// qualified act-first decision in this process.
func (s *Store) OpenStopProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	return s.openWorkProducer(ctx, lifetime, runID, s.readActiveStopRun, "stop")
}

func (s *Store) readActiveStopRun(ctx context.Context, id seam.OpaqueID, fn func(*runDoc) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	run, _, err := s.exactRun(id)
	if err != nil {
		return err
	}
	return fn(run)
}
