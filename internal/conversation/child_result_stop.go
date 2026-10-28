package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveChildStopTx(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readChildStopTx(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("child_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}

func resolveOperatorWorkStopTx(ctx context.Context, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readWorkOperatorStopTx(ctx, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("worker_roster_operator_stop_missing")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}
