package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) appendChildResultFrameTx(ctx context.Context, _ *ledger.WriteTx, producer *WorkProducer, publication seam.ChildResultPublication) (seam.ConversationFrame, error) {
	var frame seam.ConversationFrame
	obs, err := readChildResultTx(ctx, nil, producer, publication.ResultID)
	if err != nil {
		return frame, err
	}
	wake := publication.Wake
	if publication.SchemaVersion != seam.ChildResultPublicationSchema || !boundedIdentity(string(publication.ReceiptID), 512) ||
		publication.ResultReceiptID != obs.ReceiptID || wake.Producer != producer.identity || wake.ParentWorkOriginID == nil || *wake.ParentWorkOriginID != obs.ChildWorkOriginID ||
		wake.Source.ConversationID != obs.Parent.ConversationID || wake.Source.StandingAgentID != obs.Parent.StandingAgentID || wake.Destination.StandingAgentID != obs.Parent.StandingAgentID {
		return frame, admissionProtocol("child_result_frame_association", "The child result frame does not match its observation and parent wake.")
	}
	event := seam.ChildResultEvent{SchemaVersion: seam.ChildResultEventSchema, PublicationReceiptID: publication.ReceiptID, WakeWorkOriginID: wake.WorkOriginID, WakeOperationID: wake.OperationID, Observation: obs}
	body, err := json.Marshal(event)
	if err != nil || len(body) > maxJournalPayload {
		return frame, admissionProtocol("child_result_frame_bounds", "The child result event exceeds its durable bound.")
	}
	frame = seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: wake.Destination.ConversationID}, OperationID: wake.OperationID, SchemaVersion: seam.ChildResultEventSchema, EventKey: "child.result", Payload: body, CreatedAt: publication.CreatedAt}
	if err = validateWorkFrameOwnerTx(ctx, nil, wake.WorkOriginID, frame); err != nil {
		return frame, err
	}
	return appendCanonicalFrameTx(ctx, nil, frame, nil)
}
