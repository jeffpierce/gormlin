package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveChildStop(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readChildStop(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("child_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}

func resolveOperatorWorkStop(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readWorkOperatorStop(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("worker_roster_operator_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}
