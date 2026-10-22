package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const inboxColumns = "item_id,conversation_id,origin,transport,source_ref,content_json,send_json,state,revision,created_at,operation_id,boundary,sequence,cause,arrival_sequence,edited_by,interrupt_operation_id," + inboxProvenanceColumn

func scanInbox(row frameScanner) (item seam.InboxItem, err error) {
	var content, send, created, provenance string
	err = row.Scan(&item.ItemID, &item.ConversationID, &item.Origin, &item.Transport, &item.SourceRef, &content, &send,
		&item.State, &item.Revision, &created, &item.OperationID, &item.Boundary, &item.Sequence, &item.Cause, &item.ArrivalSequence, &item.EditedBy, &item.InterruptOperationID, &provenance)
	if err != nil {
		return
	}
	if err = json.Unmarshal([]byte(content), &item.Content); err != nil {
		return
	}
	if send != "null" {
		item.Send = &seam.SendCommand{}
		err = json.Unmarshal([]byte(send), item.Send)
	}
	if err == nil {
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	}
	item.Provenance = inboxProvenance(provenance, item.ItemID)
	return
}

func inboxHasContent(content seam.Content) bool {
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockImage || (block.Type == seam.ContentBlockText && strings.TrimSpace(block.Text) != "") {
			return true
		}
	}
	return false
}

func (s *Store) SubmitInbox(ctx context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	if cmd.ItemID == "" || !inboxHasContent(cmd.Content) {
		return seam.InboxItem{}, admissionProtocol("inbox_empty", "Add a message or image before sending.")
	}
	if cmd.Mode != "accumulate" && cmd.Mode != "interrupt" {
		return seam.InboxItem{}, admissionProtocol("inbox_mode", "Unknown inbox delivery mode.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.InboxItem{}, err
	}
	defer tx.Rollback()
	// The principal and conversation are the admission authority. A moving head,
	// active operation, or attached UI revision does not invalidate a correction.
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return seam.InboxItem{}, err
	}
	coord, err := coordinateTx(ctx, tx, cmd.ConversationID)
	if err != nil {
		return seam.InboxItem{}, err
	}
	old, err := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=? AND principal_id=?", cmd.ItemID, cmd.Endpoint.PrincipalID))
	if err == nil {
		if old.ConversationID != cmd.ConversationID {
			return old, admissionConflict("inbox_identity_reused", "This message identity belongs to another conversation.")
		}
		return old, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return old, err
	}
	sequence, err := nextInboxSequenceTx(ctx, tx)
	if err != nil {
		return old, err
	}
	now := time.Now().UTC()
	command := seam.SendCommand{CommandID: cmd.ItemID, StandingAgentID: coord.StandingAgentID,
		ConversationID: coord.ConversationID, ConversationHeadID: coord.HeadID, ExpectedConversationGeneration: int(coord.Generation),
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration, Input: cmd.Content,
		RouteModel: cmd.RouteModel, Stream: true, Origin: &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: cmd.AttachmentCoordinate}}
	command.SchemaVersion = seam.SchemaSendCommand
	if cmd.FallbackBinding != nil {
		command.ModelBindingID = cmd.FallbackBinding.ModelBindingID
		command.ExecutionMode = cmd.FallbackBinding.ExecutionMode
	}
	if cmd.RouteModel != nil {
		command.ExecutionMode = cmd.RouteModel.ExecutionMode
		command.ModelBindingID = ""
	}
	content, err := json.Marshal(cmd.Content)
	if err != nil {
		return old, err
	}
	send, err := json.Marshal(command)
	if err != nil {
		return old, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_inbox(item_id,conversation_id,principal_id,origin,source_ref,content_json,send_json,state,revision,created_at,arrival_sequence,interrupt_operation_id)
		VALUES(?,?,?,?,?,?,?,'pending',1,?,?,?)`, cmd.ItemID, cmd.ConversationID, cmd.Endpoint.PrincipalID, "operator", "", string(content), string(send), now.Format(time.RFC3339Nano), sequence, cmd.InterruptOperationID)
	if err != nil {
		return old, err
	}
	if err = tx.Commit(); err != nil {
		return old, err
	}
	item := seam.InboxItem{ItemID: cmd.ItemID, ConversationID: cmd.ConversationID, Origin: "operator", InterruptOperationID: cmd.InterruptOperationID, Content: cmd.Content, State: "pending", Revision: 1, ArrivalSequence: sequence, CreatedAt: now, Send: &command}
	s.log.Info("conversation.inbox.submitted", "module", "conversation", "conversation_id", cmd.ConversationID, "item_id", cmd.ItemID, "origin", "operator", "state", "pending", "mode", cmd.Mode)
	return item, nil
}

func (s *Store) ListInbox(ctx context.Context, coord seam.AttachmentCoordinate) ([]seam.InboxItem, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	if err = requireEndpointTx(ctx, tx, coord.Endpoint); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE conversation_id=? AND principal_id=? ORDER BY arrival_sequence", coord.ConversationID, coord.Endpoint.PrincipalID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []seam.InboxItem{}
	for rows.Next() {
		item, err := scanInbox(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) EditInbox(ctx context.Context, cmd seam.InboxMutation, remove bool) (seam.InboxItem, error) {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.InboxItem{}, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return seam.InboxItem{}, err
	}
	item, err := scanInbox(tx.QueryRow(ctx, "SELECT "+inboxColumns+" FROM conversation_inbox WHERE item_id=? AND conversation_id=? AND principal_id=?", cmd.ItemID, cmd.ConversationID, cmd.Endpoint.PrincipalID))
	if err != nil {
		return item, err
	}
	if item.State != "pending" && !(remove && item.State == "failed") {
		return item, admissionConflict("inbox_already_prepared", "This message has entered delivery; its saved content is unchanged.")
	}
	if cmd.ExpectedRevision != item.Revision {
		return item, admissionConflict("inbox_edit_revision", "The pending message changed; refresh it before editing.")
	}
	state := "pending"
	if remove {
		state = "removed"
	} else {
		if !inboxHasContent(cmd.Content) {
			return item, admissionProtocol("inbox_empty", "A pending message needs text or an image.")
		}
		item.Content = cmd.Content
		item.EditedBy = cmd.Endpoint.PrincipalID
	}
	raw, err := json.Marshal(item.Content)
	if err != nil {
		return item, err
	}
	_, err = tx.Exec(ctx, "UPDATE conversation_inbox SET state=?,content_json=?,edited_by=?,revision=revision+1 WHERE item_id=?", state, string(raw), item.EditedBy, cmd.ItemID)
	if err != nil {
		return item, err
	}
	item.State, item.Revision = state, item.Revision+1
	if err = finishInboxControlTx(ctx, tx, item); err != nil {
		return item, err
	}
	if err = tx.Commit(); err != nil {
		return item, err
	}
	s.log.Info("conversation.inbox.changed", "module", "conversation", "conversation_id", item.ConversationID, "item_id", item.ItemID, "state", item.State, "revision", item.Revision)
	return item, nil
}
