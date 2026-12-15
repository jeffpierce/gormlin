package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stopTargetProducer carries one live selection. The copy predates
// attachment to CancelWork, so callers cannot retarget a stop.
type stopTargetProducer struct {
	store    *Store
	producer seam.WorkProducerIdentity
	target   CancelWork
}

// Check the current attempt and origin at the moment of stopping.
func (s *Store) OpenStopTargetProducer(ctx, lifetime context.Context, w CancelWork) (*conversation.WorkProducer, error) {
	if w.stopProducer == nil {
		p, _, err := s.OpenStopProducer(ctx, lifetime, w.RunID)
		return p, err
	}
	selected := w.stopProducer
	w.stopProducer = nil
	if selected.store != s || selected.target != w {
		return nil, invalid("producer_identity", "DAG stop target does not match its producer.")
	}
	return s.newWorkProducer(lifetime, selected.producer, func(ctx context.Context, _ seam.WorkProducerIdentity, _ int64) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		r, _, err := s.exactRun(w.RunID)
		if err != nil {
			return err
		}
		task := r.task(w.TaskID)
		if task == nil || task.Current != w.AttemptID {
			return conflict("stop_attempt_superseded", "The selected DAG stop attempt is no longer current.")
		}
		attempt := r.currentAttempt(task)
		if attempt == nil || attempt.WorkOriginID != w.WorkOriginID {
			return conflict("stop_origin_changed", "The selected DAG stop origin changed.")
		}
		return nil
	})
}

// OpenStopProducer resolves retained cleanup work without a live selection.
func (s *Store) OpenStopProducer(ctx, lifetime context.Context, runID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if err := ctx.Err(); err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	run, _, err := s.exactRun(runID)
	if err != nil {
		return nil, seam.WorkProducerIdentity{}, err
	}
	id := producerIdentityForRun(run)
	p, err := s.newWorkProducer(lifetime, id, checkRunContext)
	return p, id, err
}
