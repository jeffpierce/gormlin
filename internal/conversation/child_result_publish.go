package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) PublishChildResult(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand) (out seam.ChildResultPublication, err error) {
	return s.PublishChildResultWithHook(ctx, producer, input, nil)
}

// PublishChildResultWithHook lets a same-ledger owner join a terminal source
// fact in the writer that admits the canonical inbox wake.
func (s *Store) PublishChildResultWithHook(ctx context.Context, producer *WorkProducer, input seam.ChildResultPublishCommand, hook func(context.Context, *ledger.WriteTx) error) (out seam.ChildResultPublication, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	cmd, raw, digest, err := canonicalizeChildPublication(input)
	if err != nil {
		return out, err
	}
	key, err := producerKey(producer.identity)
	if err != nil {
		return out, err
	}
	defer func() {
		if err != nil {
			s.log.Warn("conversation.child.result_publication_refused", "module", "conversation", "command_id", safeLogID(cmd.CommandID), "result_id", safeLogID(cmd.ResultID), "code", admissionErrorCode(err), "cause_type", admissionErrorCause(err))
		}
	}()
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	var previousResult, previousKey, previousDigest string
	err = tx.QueryRow(ctx, "SELECT result_id,producer_key,request_digest FROM child_result_deliveries WHERE command_id=?", cmd.CommandID).Scan(&previousResult, &previousKey, &previousDigest)
	if err == nil {
		if previousKey != key || previousResult != string(cmd.ResultID) || previousDigest != digest {
			return out, admissionConflict("child_publication_changed", "This publication command already has a different request.")
		}
		out, err = s.readChildPublicationTx(ctx, tx, producer, cmd.ResultID)
		if err == nil && hook != nil {
			err = hook(ctx, tx)
		}
		if err == nil {
			err = tx.Commit()
		}
		if err == nil {
			s.log.Info("conversation.child.result_publication_replayed", "module", "conversation", "result_id", out.ResultID, "receipt_id", out.ReceiptID, "wake_origin_id", out.Wake.WorkOriginID)
		}
		return out, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	var existingCommand string
	err = tx.QueryRow(ctx, "SELECT command_id FROM child_result_deliveries WHERE result_id=?", cmd.ResultID).Scan(&existingCommand)
	if err == nil {
		out, err = s.readChildPublicationTx(ctx, tx, producer, cmd.ResultID)
		if err == nil && hook != nil {
			err = hook(ctx, tx)
		}
		if err == nil {
			err = tx.Commit()
		}
		return out, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err = checkChildResultCommandCollision(ctx, tx, cmd.CommandID); err != nil {
		return out, err
	}
	obs, err := readChildResultTx(ctx, tx, producer, cmd.ResultID)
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
	// and source provenance, and admits the parent inbox item in this same writer.
	wake, err := s.admitChildResultWakeTx(ctx, tx, producer, wakeCmd)
	if err != nil {
		return out, err
	}
	out = seam.ChildResultPublication{SchemaVersion: seam.ChildResultPublicationSchema, CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ResultID: obs.ResultID, ResultReceiptID: obs.ReceiptID, Wake: wake, RequestDigest: digest, CreatedAt: time.Now().UTC()}
	frame, err := s.appendChildResultFrameTx(ctx, tx, producer, out)
	if err != nil {
		return out, err
	}
	out.ResultFrame = frame.FrameCoordinate
	publicationJSON, err := json.Marshal(out)
	if err != nil || len(publicationJSON) > maxJournalPayload {
		return out, admissionProtocol("child_publication_bounds", "The parent publication receipt exceeds its bound.")
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO child_result_deliveries(result_id,command_id,producer_key,request_digest,request_json,wake_origin_id,publication_json,created_at) VALUES(?,?,?,?,?,?,?,?)`, obs.ResultID, cmd.CommandID, key, digest, string(raw), wake.WorkOriginID, string(publicationJSON), out.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if hook != nil {
		if err = hook(ctx, tx); err != nil {
			return out, err
		}
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation.child.result_published", "module", "conversation", "delivery_kind", "conversation_inbox", "result_id", obs.ResultID, "child_origin_id", obs.ChildWorkOriginID, "source_receipt_id", obs.Source.ReceiptID, "receipt_id", out.ReceiptID, "wake_origin_id", wake.WorkOriginID, "wake_operation_id", wake.OperationID, "conversation_id", wake.Destination.ConversationID, "wake_sequence", wake.WakeSequence, "frame_id", out.ResultFrame.FrameID, "outcome", obs.Outcome)
	return out, nil
}
