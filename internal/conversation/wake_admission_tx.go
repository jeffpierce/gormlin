package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitWakeTx shares wake admission with parent publication; caller owns commit.
func (s *Store) admitWakeTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, cmd seam.WakeCreateCommand, acceptedJSON []byte, digest, key string) (out seam.WakeAdmission, err error) {
	return s.admitWakeTxWithSource(ctx, tx, producer, cmd, acceptedJSON, digest, key, false)
}

// admitWakeTxWithSource permits an original-parent source and a proven
// controlled-rollover destination only for the child-result publication owner.
func (s *Store) admitWakeTxWithSource(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, cmd seam.WakeCreateCommand, acceptedJSON []byte, digest, key string, rolloverSuccessor bool) (out seam.WakeAdmission, err error) {
	if err = producer.validFor(s); err != nil {
		return out, err
	}
	if emptyWakeSelection(cmd) && producer.identity.Kind != "heartbeat.occurrence" {
		return out, admissionProtocol("wake_selection_missing", "This wake source has no provider selection provenance.")
	}
	var previousDigest, previousResult, previousKind string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,origin_kind FROM work_origins WHERE producer_key=? AND command_id=?`, key, string(cmd.CommandID)).Scan(&previousDigest, &previousResult, &previousKind)
	if err == nil {
		if previousKind != wakeActionDiscriminator || previousDigest != digest {
			return out, admissionConflict("command_changed", "This producer command identity already has a different request.")
		}
		if err = json.Unmarshal([]byte(previousResult), &out); err != nil {
			return out, admissionProtocol("receipt_corrupt", "The saved wake admission receipt is invalid.")
		}
		if out.SchemaVersion != seam.WakeAdmissionSchema || out.Producer != producer.identity || out.WorkOriginID == "" || out.CommandID != cmd.CommandID {
			return out, admissionProtocol("receipt_corrupt", "The saved wake admission receipt is invalid.")
		}
		return out, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if err = producer.validator(ctx, tx, producer.identity, cmd.ProducerRevision); err != nil {
		return out, typedAdmissionError(err, seam.CodeRouteUnavailable, seam.PhaseRouting, "producer_resource_refused", "The producer resource is unavailable.")
	}
	if err = producer.lifetime.Err(); err != nil {
		return out, producerUnavailable("producer_capability_ended")
	}
	if rolloverSuccessor {
		err = validateProducerWakeSource(ctx, tx, producer.identity, cmd)
	} else {
		err = validateProducerWake(ctx, tx, producer.identity, cmd)
	}
	if err != nil {
		return out, err
	}
	parentCoordinate := cmd.Destination
	if rolloverSuccessor {
		parentCoordinate = cmd.Source
	}
	if err = validateParentOrigin(ctx, tx, cmd.ParentWorkOriginID, parentCoordinate); err != nil {
		return out, err
	}
	// Observed head, selection and attachment are provenance. The common inbox
	// dispatch resolves the conversation's current choice when it consumes a batch.
	arrivalSequence, err := nextInboxSequenceTx(ctx, tx)
	if err != nil {
		return out, err
	}
	// This is an immutable source receipt counter, not a second delivery queue.
	// Legacy source receipts can predate the inbox; never reuse their sequence.
	var sequence int64
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(CAST(json_extract(result_json,'$.wake_sequence') AS INTEGER)),0)+1 FROM work_origins
    WHERE origin_kind='wake' AND destination_conversation_id=? AND destination_standing_agent_id=?`, cmd.Destination.ConversationID, cmd.Destination.StandingAgentID).Scan(&sequence); err != nil {
		return out, err
	}
	rootID, err := parentRootTx(ctx, tx, cmd.Destination.ConversationID)
	if err != nil {
		return out, err
	}
	created := time.Now().UTC()
	out = seam.WakeAdmission{SchemaVersion: seam.WakeAdmissionSchema, WorkOriginID: seam.NewOpaqueID(), CommandID: cmd.CommandID,
		OperationID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Producer: producer.identity,
		ProducerRevision: cmd.ProducerRevision, ParentWorkOriginID: cmd.ParentWorkOriginID, Source: cmd.Source, Destination: cmd.Destination,
		Binding: cmd.Binding, RouteModel: cmd.RouteModel, ConfigRevision: cmd.ExpectedConfigRevision, Upstream: cmd.Upstream, WakeSequence: sequence,
		RequestDigest: digest, CreatedAt: created}
	event := seam.WorkQueuedEvent{SchemaVersion: seam.WorkQueuedSchema, WorkOriginID: out.WorkOriginID, OperationID: out.OperationID,
		ReceiptID: out.ReceiptID, Producer: producer.identity, Source: cmd.Source, Destination: cmd.Destination, WakeSequence: sequence, Input: cmd.Input}
	eventJSON, err := json.Marshal(event)
	if err != nil || len(eventJSON) > maxJournalPayload {
		return out, admissionProtocol("event_bounds", "The queued wake event exceeds the bounded durable size limit.")
	}
	resultJSON, err := json.Marshal(out)
	if err != nil {
		return out, admissionProtocol("receipt_encoding", "The wake admission receipt could not be encoded.")
	}
	if err = insertWakeWorkOrigin(ctx, tx, key, producer.identity, cmd, rootID, acceptedJSON, digest, resultJSON, out); err != nil {
		return out, err
	}
	if err = insertWakeInboxTx(ctx, tx, producer.identity, cmd, out, arrivalSequence); err != nil {
		return out, err
	}
	frame, err := appendWorkFrameTx(ctx, tx, out.WorkOriginID, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.Destination.ConversationID},
		OperationID: out.OperationID, SchemaVersion: seam.WorkQueuedSchema, EventKey: "work.queued", Payload: eventJSON, CreatedAt: created})
	if err != nil {
		return out, err
	}
	out.Frame = frame.FrameCoordinate
	resultJSON, err = json.Marshal(out)
	if err != nil {
		return out, admissionProtocol("receipt_encoding", "The wake admission receipt could not be encoded.")
	}
	if _, err = tx.Exec(ctx, `UPDATE work_origins SET result_json=? WHERE work_origin_id=?`, string(resultJSON), string(out.WorkOriginID)); err != nil {
		return out, err
	}

	return out, nil
}
