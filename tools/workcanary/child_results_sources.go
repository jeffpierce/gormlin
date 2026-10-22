package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func captureChildResultOne(ctx context.Context, p *profile, producer *conversation.WorkProducer, revision int64, origin seam.OpaqueID, source seam.ChildResultSource) (seam.ChildResultObservation, childCaptureReceipt, error) {
	cmd := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: revision, ChildWorkOriginID: origin, Source: source}
	obs, err := p.store.CaptureChildResult(ctx, producer, cmd)
	if err != nil {
		return seam.ChildResultObservation{}, childCaptureReceipt{}, err
	}
	return obs, childCaptureReceipt{CommandID: cmd.CommandID, ResultID: obs.ResultID, ReceiptID: obs.ReceiptID, OriginID: origin, SourceKind: source.Kind, SourceOperationID: source.OperationID, SourceReceiptID: source.ReceiptID, Sequence: obs.ResultSequence}, nil
}
