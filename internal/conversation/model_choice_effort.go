package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadConversationEffortOverride(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (string, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Close()
	if err := requireEndpointTx(ctx, tx, endpoint); err != nil {
		return "", err
	}
	if _, err := coordinateTx(ctx, tx, id); err != nil {
		return "", err
	}
	var effort string
	err = tx.QueryRow(ctx, `SELECT effort FROM conversation_model_choices WHERE conversation_id=?`, id).Scan(&effort)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return effort, err
}

func (s *Store) SetConversationModelEffort(ctx context.Context, cmd seam.SetConversationModelEffortCommand) (result seam.ConversationModelChoice, err error) {
	// The existing command receipt table intentionally admits only the route
	// choice action. The effort override is an update to that same choice row;
	// its effort field is included in the request digest to distinguish writes.
	const action = modelChoiceConversationAction
	if cmd.Effort != "" && !seam.ValidReasoningEffort(cmd.Effort) {
		return result, catalogError(seam.CodeConfigInvalid, "model_choice_effort_invalid", "Choose a valid native effort token or inherit the agent and Admin defaults.")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	scope := modelChoiceScope{conversationID: cmd.ConversationID, attachmentID: cmd.AttachmentID, attachmentRevision: cmd.ExpectedAttachmentRevision}
	effort := cmd.Effort
	ack, replay, err := readModelChoiceCommandAck(ctx, tx, action, cmd.CatalogActionOwner, scope, seam.RouteModelIntent{}, &effort)
	if err != nil {
		return result, err
	}
	if replay {
		if err := json.Unmarshal([]byte(ack), &result); err != nil {
			return result, err
		}
		if err := tx.Commit(); err != nil {
			return result, err
		}
		return result, nil
	}
	if err := rejectModelChoiceCommandCollision(ctx, tx, cmd.CommandID); err != nil {
		return result, err
	}
	if _, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID,
		AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID}); err != nil {
		return result, err
	}
	if _, err := coordinateTx(ctx, tx, cmd.ConversationID); err != nil {
		return result, err
	}
	var raw string
	var prior int64
	err = tx.QueryRow(ctx, `SELECT choice_json,revision FROM conversation_model_choices WHERE conversation_id=?`, cmd.ConversationID).Scan(&raw, &prior)
	if errors.Is(err, sql.ErrNoRows) {
		raw, prior, err = "null", 0, nil
	}
	if err != nil {
		return result, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_model_choices(conversation_id,choice_json,effort,revision,updated_at)
		VALUES(?,?,?,?,?) ON CONFLICT(conversation_id) DO UPDATE SET effort=excluded.effort,
		revision=conversation_model_choices.revision+1,updated_at=excluded.updated_at`, cmd.ConversationID, raw, effort, prior+1,
		time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return result, err
	}
	var route seam.RouteModelIntent
	if json.Unmarshal([]byte(raw), &route) == nil && route.SelectionComplete() {
		result.RouteModel, result.Source = &route, "saved"
	} else {
		result.Source = "none"
	}
	result.ConversationID, result.Effort, result.EffortOverride, result.Revision = cmd.ConversationID, effort, effort, prior+1
	ackBytes, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if err := insertModelChoiceCommandAck(ctx, tx, action, cmd.CatalogActionOwner, scope, seam.RouteModelIntent{}, ackBytes, &effort); err != nil {
		return result, err
	}
	if err := tx.Commit(); err != nil {
		return result, err
	}
	s.log.Info("conversation.model_choice.effort", "module", "conversation", "command_id", cmd.CommandID,
		"conversation_id", cmd.ConversationID, "revision", result.Revision, "source", "chat", "inherits", effort == "")
	return result, nil
}

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
