package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) appendChildResultFrame(ctx context.Context, producer *WorkProducer, publication seam.ChildResultPublication) (seam.ConversationFrame, error) {
	var frame seam.ConversationFrame
	obs, err := readChildResult(ctx, producer, publication.ResultID)
	if err != nil {
		return frame, err
	}
	wake := publication.Wake
	event := seam.ChildResultEvent{SchemaVersion: seam.ChildResultEventSchema, PublicationReceiptID: publication.ReceiptID, WakeWorkOriginID: wake.WorkOriginID, WakeOperationID: wake.OperationID, ResultReference: &seam.ChildResultReference{ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, ChildWorkOriginID: obs.ChildWorkOriginID}}
	body, err := json.Marshal(event)
	if err != nil || len(body) > maxJournalPayload {
		return frame, admissionProtocol("child_result_frame_bounds", "The child result event exceeds its durable bound.")
	}
	frame = seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: wake.Destination.ConversationID}, OperationID: wake.OperationID, SchemaVersion: seam.ChildResultEventSchema, EventKey: "child.result", Payload: body, CreatedAt: publication.CreatedAt}
	if err = validateWorkFrameOwner(ctx, wake.WorkOriginID, frame); err != nil {
		return frame, err
	}
	return appendCanonicalFrame(ctx, frame, nil)
}
