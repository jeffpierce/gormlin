package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PublishChildResult(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand) (out seam.ChildResultPublication, err error) {
	return s.PublishChildResultWithHook(ctx, producer, input, nil)
}

// PublishChildResultWithHook lets an owner join a terminal source fact to the
// moment the canonical inbox wake is admitted. The hook runs after the wake
// and frame are in place, or after the quiet record of a result that the
// fan-in rule (decideChildWake) keeps from waking the parent.
func (s *Store) PublishChildResultWithHook(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand, hook func(context.Context, seam.ChildResultDisposition) error) (out seam.ChildResultPublication, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	cmd, err := canonicalizeChildPublication(input)
	if err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			refusalLog(s.log, err, "conversation.child.result_publication_refused", "module", "conversation", "command_id", safeLogID(cmd.CommandID), "result_id", safeLogID(cmd.ResultID), "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	st, err := s.children()
	if err != nil {
		return out, err
	}
	// A result already published stays published: answer with that publication.
	// A result already recorded without a wake keeps that disposition.
	st.mu.Lock()
	prior, published := st.published[cmd.ResultID]
	quiet, recordedQuiet := st.quiet[cmd.ResultID]
	st.mu.Unlock()
	if published {
		out, err = s.readChildPublication(ctx, producer, cmd.ResultID)
		if err == nil && hook != nil {
			err = hook(ctx, seam.ChildResultDisposition{Reason: "published"})
		}
		if err == nil {
			s.log.Info("conversation.child.result_publication_existing", "module", "conversation", "result_id", prior.ResultID, "receipt_id", prior.ReceiptID, "wake_origin_id", prior.Wake.WorkOriginID)
		}
		return out, err
	}
	obs, err := readChildResult(ctx, producer, cmd.ResultID)
	if err != nil {
		return out, err
	}
	if recordedQuiet {
		if hook != nil {
			if err = hook(ctx, quiet.disposition()); err != nil {
				return out, err
			}
		}
		s.log.Info("conversation.child.result_quiet_existing", "module", "conversation", "result_id", quiet.ResultID, "receipt_id", quiet.ReceiptID, "reason", quiet.Reason, "folded_into", quiet.FoldedInto)
		return quietPublication(obs, quiet), nil
	}
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return out, admissionProtocol("local_abandon_capture_only", "Local abandonment is an unknown outcome. It cannot publish a parent wake; explicitly retry the task after acknowledging the unknown remote effects.")
	}
	delivered := shapeChildDelivery(obs)
	decision := s.decideChildWake(obs, delivered.Transcript)
	var folded []seam.OpaqueID
	if decision.Wake {
		delivered.QuietTurns, folded = st.pendingQuietFold(obs.ChildWorkOriginID)
		if decision.Reason == wakeReasonIdle {
			delivered.Transcript.FinalTextNote = childIdleNoTextNote
		}
	}
	shaped := delivered.Transcript
	wakeInput, err := encodeChildDelivery(delivered)
	if err != nil {
		refusalLog(s.log, err, "conversation.child.result_delivery_refused", "module", "conversation", "result_id", obs.ResultID, "child_conversation_id", obs.Child.ConversationID, "parent_conversation_id", obs.Parent.ConversationID, "transcript_blocks", shaped.Blocks, "transcript_bytes", shaped.TranscriptBytes, "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		return out, err
	}
	logChildDeliveryShape(s, obs, shaped, wakeInput, decision)
	if !decision.Wake {
		return s.recordQuietChildResult(ctx, st, obs, decision, hook)
	}
	childID := obs.ChildWorkOriginID
	wakeCmd := seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: &childID, Source: cmd.Parent, Destination: cmd.Parent, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, Input: wakeInput, OriginalAttachment: cmd.OriginalAttachment,
		InboxOrigin: "agent", InboxSourceRef: "child result " + string(obs.ResultID), InboxChildResult: childResultDeclaration(obs.ResultID)}
	// This shared helper validates actual producer, current parent CAS,
	// and source provenance, and admits the parent inbox item.
	wake, err := s.admitChildResultWake(ctx, producer, wakeCmd)
	if err != nil {
		return out, err
	}
	out = seam.ChildResultPublication{SchemaVersion: seam.ChildResultPublicationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: wake, CreatedAt: time.Now().UTC()}
	frame, err := s.appendChildResultFrame(ctx, producer, out)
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
	if err = s.recordChildPublicationDurable(obs.ChildWorkOriginID, out); err != nil {
		s.log.Error("conversation.child.publication_record_failed", "module", "conversation", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "cause", err.Error())
		return out, err
	}
	if len(folded) > 0 {
		s.markQuietFolded(st, obs.ChildWorkOriginID, obs.ResultID, folded)
	}
	if hook != nil {
		if err = hook(ctx, seam.ChildResultDisposition{Reason: decision.Reason, Outstanding: decision.Outstanding.total(), Children: decision.Outstanding.Children + decision.Outstanding.QuietChildren, Jobs: decision.Outstanding.Jobs}); err != nil {
			return out, err
		}
	}
	s.log.Info("conversation.child.result_published", "module", "conversation", "delivery_kind", "conversation_inbox", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "source_receipt_id", obs.Source.ReceiptID, "receipt_id", out.ReceiptID, "wake_origin_id", wake.WorkOriginID, "wake_operation_id", wake.OperationID, "conversation_id", wake.Destination.ConversationID, "wake_sequence", wake.WakeSequence, "frame_id", out.ResultFrame.FrameID, "outcome", obs.Outcome,
		"wake_reason", decision.Reason, "final_text", shaped.FinalText, "quiet_turns_folded", len(folded))
	return out, nil
}
