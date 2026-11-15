package conversation

import (
	"context"
	"errors"
	"reflect"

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
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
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
	obs, err := readChildResult(ctx, producer, cmd.ResultID)
	if err != nil {
		return out, err
	}
	registeredOrigin := obs.ChildWorkOriginID
	finish, err := s.homes.Jobs.BeginOwnerOperation(ctx, string(registeredOrigin))
	if err != nil {
		return out, err
	}
	defer finishAfterStateNotifications(ctx, finish)
	if err = s.verifyHistoricalAdmissionDecision(ctx, producer, obs); err != nil {
		return out, err
	}
	finishPublication, err := claimChildPublication(st, cmd.ResultID, true)
	if err != nil {
		return out, err
	}
	defer finishPublication()
	if err = s.reconcileQuietPublication(ctx, st, producer, cmd, obs); err != nil {
		return out, err
	}
	verified := obs
	st.publishMu.Lock()
	defer st.publishMu.Unlock()
	obs, err = readChildResult(ctx, producer, cmd.ResultID)
	if err != nil {
		return out, err
	}
	if obs.ChildWorkOriginID != registeredOrigin {
		return out, admissionConflict("child_publication_result_changed", "The child result owner changed while publication was starting.")
	}
	if !reflect.DeepEqual(obs, verified) {
		return out, admissionConflict("child_publication_result_changed", "The child result changed while its source was being verified.")
	}
	if err = checkQuietPublicationOrigin(st, obs.ChildWorkOriginID); err != nil {
		return out, err
	}
	if err = s.verifyRetainedChildResult(obs); err != nil {
		return out, err
	}
	// A result already published stays published: answer with that publication.
	// A result already recorded without a wake keeps that disposition.
	st.mu.Lock()
	prior, published := st.published[cmd.ResultID]
	quiet, recordedQuiet := st.quiet[cmd.ResultID]
	progress, progressing := st.progress[cmd.ResultID]
	st.mu.Unlock()
	if progressing && progress.HookPending && hook == nil {
		return out, admissionProtocol("child_publication_accounting_pending", "The retained publication still requires its owner accounting hook before settlement.")
	}
	if published && !progressing {
		confirmed, proofErr := s.legacyChildPublicationDelivered(ctx, obs, prior)
		if proofErr != nil {
			return out, proofErr
		}
		if !confirmed {
			return out, childPublicationReviewError{}
		}
		return prior, nil
	}
	if published && !(progressing && progress.restarted) {
		if progressing {
			if err = s.finishChildPublicationProgress(ctx, st, progress); err != nil {
				return out, err
			}
		}
		out, err = s.readChildPublication(ctx, producer, cmd.ResultID)
		if err == nil && hook != nil && progressing && progress.Phase != "settled" {
			disposition := seam.ChildResultDisposition{Reason: "published"}
			if progressing {
				disposition = progress.Decision.disposition()
			}
			err = runChildPublicationHook(ctx, st, hook, disposition)
		}
		if err == nil && progressing {
			err = s.setChildPublicationPhase(ctx, st, cmd.ResultID, "settled")
		}
		if err == nil {
			s.log.Info("conversation.child.result_publication_existing", "module", "conversation", "result_id", prior.ResultID, "receipt_id", prior.ReceiptID, "wake_origin_id", prior.Wake.WorkOriginID)
		}
		return out, err
	}
	if recordedQuiet {
		if err = s.finishQuietChildHook(ctx, st, quiet, hook); err != nil {
			return out, err
		}
		s.log.Info("conversation.child.result_quiet_existing", "module", "conversation", "result_id", quiet.ResultID, "receipt_id", quiet.ReceiptID, "reason", quiet.Reason, "folded_into", quiet.FoldedInto)
		return quietPublication(obs, quiet), nil
	}
	if obs.Source.Kind == childSourceNativeAbandon || obs.Source.Kind == childSourceOrdinaryAbandon {
		return out, admissionProtocol("local_abandon_capture_only", "Local abandonment is an unknown outcome. It cannot publish a parent wake; explicitly retry the task after acknowledging the unknown remote effects.")
	}
	if !progressing && obs.Producer.Kind == MessageWorkProducerKind && obs.Outcome == seam.OutcomeCompleted {
		conversations := map[seam.OpaqueID]bool{obs.Child.ConversationID: true}
		if frame, ok := operationFrame(obs.Source.OperationID, "accepted"); ok {
			conversations[frame.ConversationID] = true
		}
		if err = checkQuietDescendants(st, conversations); err != nil {
			return out, err
		}
	}
	delivered := shapeChildDelivery(obs)
	decision := s.decideChildWake(obs, delivered.Transcript)
	if progressing {
		decision = progress.Decision
		decision.Wake = true
	}
	var folded []seam.OpaqueID
	if decision.Wake {
		delivered.QuietTurns, folded = st.pendingQuietFold(obs.ChildWorkOriginID)
		if progressing {
			folded = progress.Folded
		}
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
		return s.recordQuietChildResult(ctx, st, producer, cmd, obs, decision, hook)
	}
	childID := obs.ChildWorkOriginID
	wakeCmd := seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: &childID, Source: cmd.Parent, Destination: cmd.Parent, Binding: cmd.Binding, RouteModel: cmd.RouteModel, ExpectedConfigRevision: cmd.ExpectedConfigRevision, Input: wakeInput, OriginalAttachment: cmd.OriginalAttachment,
		InboxOrigin: "agent", InboxSourceRef: "child result " + string(obs.ResultID), InboxChildResult: childResultDeclaration(obs.ResultID)}
	out, err = s.publishChildWake(ctx, producer, st, cmd, obs, wakeCmd, decision, folded, hook != nil)
	if err != nil {
		// Terminal accounting follows the frozen fan-in decision even when a
		// previous process's wake needs review. Failed accounting remains retryable.
		review := isChildPublicationReview(err)
		var hookErr error
		if review && hook != nil && !(progressing && (progress.Phase == "settled" || progress.Phase == "review")) {
			hookErr = runChildPublicationHook(ctx, st, hook, seam.ChildResultDisposition{Reason: "delivery_unknown", Outstanding: decision.Outstanding.total(), Children: decision.Outstanding.Children + decision.Outstanding.QuietChildren, Jobs: decision.Outstanding.Jobs})
		}
		if review && hookErr == nil {
			hookErr = s.setChildPublicationPhase(ctx, st, cmd.ResultID, "review")
		}
		return out, errors.Join(err, hookErr)
	}
	wake := out.Wake
	if len(folded) > 0 {
		s.markQuietFolded(ctx, st, obs.ChildWorkOriginID, obs.ResultID, folded)
	}
	if hook != nil && !(progressing && (progress.Phase == "settled" || progress.Phase == "review")) {
		if err = runChildPublicationHook(ctx, st, hook, seam.ChildResultDisposition{Reason: decision.Reason, Outstanding: decision.Outstanding.total(), Children: decision.Outstanding.Children + decision.Outstanding.QuietChildren, Jobs: decision.Outstanding.Jobs}); err != nil {
			return out, err
		}
	}
	if err = s.setChildPublicationPhase(ctx, st, cmd.ResultID, "settled"); err != nil {
		return out, err
	}
	s.log.Info("conversation.child.result_published", "module", "conversation", "delivery_kind", "conversation_inbox", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "source_receipt_id", obs.Source.ReceiptID, "receipt_id", out.ReceiptID, "wake_origin_id", wake.WorkOriginID, "wake_operation_id", wake.OperationID, "conversation_id", wake.Destination.ConversationID, "wake_sequence", wake.WakeSequence, "frame_id", out.ResultFrame.FrameID, "outcome", obs.Outcome,
		"wake_reason", decision.Reason, "final_text", shaped.FinalText, "quiet_turns_folded", len(folded))
	return out, nil
}
