package conversation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveChildStopTx(ctx context.Context, q catalogReader, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readChildStopTx(ctx, q, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("child_stop_missing")
	}
	if stop.OperationID != out.Source.OperationID || stop.ReceiptID != out.Source.ReceiptID || stop.Outcome != seam.OutcomeCancelled || stop.Child != out.Child || stop.Parent != out.Parent {
		return admissionProtocol("child_result_stop_association", "The stop receipt does not belong to this child result source.")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}

func resolveOperatorWorkStopTx(ctx context.Context, q catalogReader, producer *WorkProducer, out *seam.ChildResultObservation) error {
	stop, err := readWorkOperatorStopTx(ctx, q, producer, out.ChildWorkOriginID)
	if err != nil {
		return err
	}
	if stop == nil {
		return conversationMissing("worker_roster_operator_stop_missing")
	}
	if stop.StopID != out.Source.ReceiptID || stop.LatestOperationID != out.Source.OperationID || stop.Child != out.Child || stop.Parent != out.Parent {
		return admissionProtocol("worker_roster_operator_stop_association", "The operator stop does not belong to this child result source.")
	}
	out.Outcome, out.SourceObservedAt = seam.OutcomeCancelled, stop.CreatedAt
	return nil
}
