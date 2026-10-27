package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PublishChildResult(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand) (out seam.ChildResultPublication, err error) {
	return s.PublishChildResultWithHook(ctx, producer, input, nil)
}

// PublishChildResultWithHook lets an owner join a terminal source fact to the
// moment the canonical inbox wake is admitted. The hook receives no ledger
// writer any more (nil); it runs after the wake and frame are in place.
func (s *Store) PublishChildResultWithHook(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand, hook func(context.Context, *ledger.WriteTx) error) (out seam.ChildResultPublication, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	cmd, _, digest, err := canonicalizeChildPublication(input)
	if err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			s.log.Warn("conversation.child.result_publication_refused", "module", "conversation", "command_id", safeLogID(cmd.CommandID), "result_id", safeLogID(cmd.ResultID), "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	st, err := s.children()
	if err != nil {
		return out, err
	}
	// A result already published stays published: answer with that publication.
	st.mu.Lock()
	prior, published := st.published[cmd.ResultID]
	st.mu.Unlock()
	if published {
		out, err = s.readChildPublicationTx(ctx, nil, producer, cmd.ResultID)
		if err == nil && hook != nil {
			err = hook(ctx, nil)
		}
		if err == nil {
			s.log.Info("conversation.child.result_publication_existing", "module", "conversation", "result_id", prior.ResultID, "receipt_id", prior.ReceiptID, "wake_origin_id", prior.Wake.WorkOriginID)
		}
		return out, err
	}
	obs, err := readChildResultTx(ctx, nil, producer, cmd.ResultID)
	if err != nil {
		return out, err
	}
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return out, admissionProtocol("local_abandon_capture_only", "Local abandonment is an unknown outcome. It cannot publish a parent wake; explicitly retry the task after acknowledging the unknown remote effects.")
	}
	if cmd.Parent.ConversationID != obs.Parent.ConversationID || cmd.Parent.StandingAgentID != obs.Parent.StandingAgentID {
		return out, admissionConflict("child_result_parent_mismatch", "The child result belongs to a different parent.")
	}
	wakeInput, shaped, err := childResultInput(obs)
	if err != nil {
		s.log.Warn("conversation.child.result_delivery_refused", "module", "conversation", "result_id", obs.ResultID, "child_conversation_id", obs.Child.ConversationID, "parent_conversation_id", obs.Parent.ConversationID, "transcript_blocks", shaped.Blocks, "transcript_bytes", shaped.TranscriptBytes, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		return out, err
	}
	logChildDeliveryShape(s, obs, shaped, wakeInput)
	childID := obs.ChildWorkOriginID
	wakeCmd := seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: &childID, Source: cmd.Parent, Destination: cmd.Parent, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, Input: wakeInput, OriginalAttachment: cmd.OriginalAttachment,
		InboxOrigin: "agent", InboxSourceRef: "child result " + string(obs.ResultID)}
	// This shared helper validates actual producer, principal, current parent CAS,
	// and source provenance, and admits the parent inbox item.
	wake, err := s.admitChildResultWakeTx(ctx, nil, producer, wakeCmd)
	if err != nil {
		return out, err
	}
	out = seam.ChildResultPublication{SchemaVersion: seam.ChildResultPublicationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: wake, RequestDigest: digest, CreatedAt: time.Now().UTC()}
	frame, err := s.appendChildResultFrameTx(ctx, nil, producer, out)
	if err != nil {
		return out, err
	}
	out.ResultFrame = frame.FrameCoordinate
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	st.mu.Lock()
	st.published[obs.ResultID] = out
	st.mu.Unlock()
	if hook != nil {
		if err = hook(ctx, nil); err != nil {
			return out, err
		}
	}
	s.log.Info("conversation.child.result_published", "module", "conversation", "delivery_kind", "conversation_inbox", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "source_receipt_id", obs.Source.ReceiptID, "receipt_id", out.ReceiptID, "wake_origin_id", wake.WorkOriginID, "wake_operation_id", wake.OperationID, "conversation_id", wake.Destination.ConversationID, "wake_sequence", wake.WakeSequence, "frame_id", out.ResultFrame.FrameID, "outcome", obs.Outcome)
	return out, nil
}
