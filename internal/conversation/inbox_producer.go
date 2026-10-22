package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func nextInboxSequenceTx(ctx context.Context, tx *ledger.WriteTx) (int64, error) {
	var sequence int64
	err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(arrival_sequence),0)+1 FROM conversation_inbox`).Scan(&sequence)
	return sequence, err
}

func insertWakeInboxTx(ctx context.Context, tx *ledger.WriteTx, producer seam.WorkProducerIdentity, cmd seam.WakeCreateCommand, wake seam.WakeAdmission, sequence int64) error {
	origin, source := cmd.InboxOrigin, cmd.InboxSourceRef
	if origin == "" {
		origin = "wake"
	}
	goalProducer := origin == "goal" && source != "" &&
		(producer.Kind == GoalCommandWorkProducerKind || producer.Kind == MessageWorkProducerKind)
	if origin != "agent" && origin != "job" && origin != "wake" && !goalProducer && !(origin == "operator" && producer.Kind == "review.feedback") {
		return admissionProtocol("inbox_origin", "Invalid producer inbox origin.")
	}
	if source == "" {
		source = fmt.Sprintf("%s %s", producer.Kind, producer.ResourceID)
	}
	coordinate, err := coordinateTx(ctx, tx, wake.Destination.ConversationID)
	if err != nil {
		return err
	}
	send := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand}, CommandID: wake.CommandID,
		StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID, ConversationHeadID: coordinate.HeadID,
		ExpectedConversationGeneration: int(coordinate.Generation), MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: cmd.Input, Stream: true, ModelBindingID: cmd.Binding.ModelBindingID, ExecutionMode: cmd.Binding.ExecutionMode}
	if cmd.RouteModel != nil {
		choice := cmd.RouteModel.RouteModelIntent
		send.RouteModel = &choice
		send.ModelBindingID = ""
		send.ExecutionMode = choice.ExecutionMode
	}
	content, err := json.Marshal(cmd.Input)
	if err != nil {
		return err
	}
	body, err := json.Marshal(send)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_inbox(item_id,conversation_id,principal_id,origin,source_ref,content_json,send_json,state,revision,created_at,arrival_sequence)
 VALUES(?,?,?,?,?,?,?,'pending',1,?,?)`, wake.WorkOriginID, coordinate.ConversationID, producer.PrincipalID, origin, source, string(content), string(body), wake.CreatedAt.Format("2006-01-02T15:04:05.999999999Z07:00"), sequence)
	return err
}

// ListPendingInboxOwners activates conversations through the current host endpoint.
// The producer item keeps its own identity; no UI attachment owns its lifetime.
func (s *Store) ListPendingInboxOwners(ctx context.Context, endpoint seam.SurfaceEndpoint) ([]seam.AttachmentCoordinate, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT conversation_id FROM conversation_inbox WHERE principal_id=? AND state IN ('pending','preparing') ORDER BY conversation_id`, endpoint.PrincipalID)
	if err != nil {
		return nil, err
	}
	var ids []seam.OpaqueID
	for rows.Next() {
		var id seam.OpaqueID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	owners := make([]seam.AttachmentCoordinate, 0, len(ids))
	for _, id := range ids {
		a, e := openAttachmentTx(ctx, tx, endpoint, id)
		if e != nil {
			return nil, e
		}
		owners = append(owners, seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision, ConversationID: id})
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return owners, nil
}

func (s *Store) ReadInboxWake(ctx context.Context, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.InboxDelivery{}, err
	}
	defer tx.Close()
	return readInboxWakeTx(ctx, tx, producer, origin, s.transcriptFiles)
}

func readInboxWakeTx(ctx context.Context, q catalogReader, producer *WorkProducer, origin seam.OpaqueID, fileStores ...*TranscriptFiles) (out seam.InboxDelivery, err error) {
	if producer == nil || producer.store == nil {
		return out, producerUnavailable("producer_capability_invalid")
	}
	if err = producer.validFor(producer.store); err != nil {
		return out, err
	}
	view, err := (&WorkDispatch{store: producer.store, producer: producer, command: seam.WorkDispatchCommand{WorkOriginID: origin}}).loadOrigin(ctx, q)
	if err != nil {
		return out, err
	}
	if view.kind != "wake" {
		return out, conversationMissing("inbox_origin_kind")
	}
	out.Item, err = scanInbox(q.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=? AND principal_id=?", origin, producer.identity.PrincipalID))
	if err != nil {
		return out, err
	}
	if out.Item.ConversationID != view.target.ConversationID {
		_, chain, resolveErr := inboxDestinationTx(ctx, q, view.target)
		if resolveErr != nil {
			return out, resolveErr
		}
		if _, qualified := chain[out.Item.ConversationID]; !qualified {
			return out, admissionProtocol("inbox_rollover_destination", "The inbox item is outside its source's committed conversation chain.")
		}
	}
	if out.Item.OperationID == "" {
		return out, nil
	}
	// A preparing claim is not a provider acceptance. Read the actual journal.
	var state, raw string
	err = q.QueryRow(ctx, `SELECT state,accepted_json FROM dispatch_intents WHERE operation_id=?`, out.Item.OperationID).Scan(&state, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	if raw == "" {
		return out, nil
	}
	var accepted seam.Accepted
	if json.Unmarshal([]byte(raw), &accepted) != nil || accepted.OperationID != out.Item.OperationID || accepted.ConversationID != out.Item.ConversationID || accepted.State != seam.AcceptanceAccepted {
		return out, admissionProtocol("inbox_accepted_association", "The inbox operation acceptance does not match its item.")
	}
	out.Accepted = &accepted
	out.Result, err = readAcceptedOperationResultTx(ctx, q, accepted, 0, fileStores...)
	return out, err
}

// ReadInboxWakeTx keeps a source projection and its batch delivery in one snapshot.
func (s *Store) ReadInboxWakeTx(ctx context.Context, tx *ledger.ReadTx, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.InboxDelivery{}, admissionProtocol("transaction_owner", "The inbox read transaction does not belong to this store.")
	}
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	return readInboxWakeTx(ctx, tx, producer, origin, s.transcriptFiles)
}

// ReadInboxWakeWriteTx observes retained delivery inside a caller-owned writer.
func (s *Store) ReadInboxWakeWriteTx(ctx context.Context, tx *ledger.WriteTx, producer *WorkProducer, origin seam.OpaqueID) (seam.InboxDelivery, error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return seam.InboxDelivery{}, admissionProtocol("transaction_owner", "The inbox writer does not belong to this store.")
	}
	if err := producer.validFor(s); err != nil {
		return seam.InboxDelivery{}, err
	}
	return readInboxWakeTx(ctx, tx, producer, origin, s.transcriptFiles)
}
