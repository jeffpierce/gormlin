package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const conversationSelectionAction = "conversation-selection-set"

type selectionActionApply func(context.Context, *ledger.WriteTx, *seam.ConversationSelectionMutation) error

// selectionDigest intentionally binds the command to a principal, not to an
// endpoint incarnation. A current endpoint must still be live and owned by
// that same principal before a restart replay is accepted.
func selectionDigest(owner seam.CatalogActionOwner, command seam.ConversationSelectionCommand) (string, error) {
	body, err := json.Marshal(struct {
		Action  string
		Owner   seam.OpaqueID
		Request struct {
			CommandID, AttachmentID, ConversationID               seam.OpaqueID
			ExpectedAttachmentRevision, ExpectedSelectionRevision int64
		}
	}{conversationSelectionAction, owner.Endpoint.PrincipalID, struct {
		CommandID, AttachmentID, ConversationID               seam.OpaqueID
		ExpectedAttachmentRevision, ExpectedSelectionRevision int64
	}{owner.CommandID, command.AttachmentID, command.ConversationID,
		command.ExpectedAttachmentRevision, command.ExpectedSelectionRevision}})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func (s *Store) selectionAction(ctx context.Context, command seam.ConversationSelectionCommand, apply selectionActionApply) (result seam.ConversationSelectionMutation, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("conversation selection refused", "module", "conversation", "command_id", command.CommandID, "endpoint_id", command.Endpoint.EndpointID, "conversation_id", command.ConversationID, "cause", err.Error())
			return
		}
		var selected seam.OpaqueID
		if result.Selection.ConversationID != nil {
			selected = *result.Selection.ConversationID
		}
		s.log.Info("conversation selection observed", "module", "conversation", "receipt", true, "command_id", result.CommandID, "receipt_id", result.ReceiptID, "endpoint_id", command.Endpoint.EndpointID, "conversation_id", selected, "selection_revision", result.Selection.Revision)
	}()
	if command.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A conversation selection requires a command identity.")
	}
	digest, err := selectionDigest(command.CatalogActionOwner, command)
	if err != nil {
		return result, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, command.Endpoint); err != nil {
		return result, err
	}
	var previousDigest, previousJSON, previousAction, previousPrincipal string
	err = tx.QueryRow(ctx, `SELECT a.request_digest,a.result_json,a.action,p.principal_id
		FROM conversation_actions a JOIN surface_endpoints p ON p.endpoint_id=a.endpoint_id
		WHERE a.command_id=?`, string(command.CommandID)).Scan(&previousDigest, &previousJSON, &previousAction, &previousPrincipal)
	if err == nil {
		if previousAction != conversationSelectionAction || previousPrincipal != string(command.Endpoint.PrincipalID) || previousDigest != digest {
			return result, catalogError(seam.CodeConversationActionConflict, "command_changed", "This selection command belongs to a different principal or payload.")
		}
		if err = json.Unmarshal([]byte(previousJSON), &result); err != nil {
			return result, err
		}
		return result, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	var used int
	if err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations WHERE command_id=?) +
		(SELECT count(*) FROM dispatch_intents WHERE command_id=?)`, string(command.CommandID), string(command.CommandID)).Scan(&used); err != nil {
		return result, err
	}
	if used != 0 {
		return result, catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to a message operation.")
	}
	result = seam.ConversationSelectionMutation{CommandID: command.CommandID, OperationID: seam.NewOpaqueID(),
		TraceID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), Action: conversationSelectionAction, CreatedAt: time.Now().UTC()}
	if err = apply(ctx, tx, &result); err != nil {
		return result, err
	}
	body, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if result.Selection.ConversationID == nil {
		return result, catalogError(seam.CodeConversationMissing, "conversation_missing", "A saved selection requires an exact conversation.")
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_actions(command_id,request_digest,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`, string(command.CommandID), digest, conversationSelectionAction, string(result.OperationID), string(result.TraceID), string(result.ReceiptID), string(command.Endpoint.EndpointID), string(*result.Selection.ConversationID), string(body), result.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return result, err
	}
	if err = tx.Commit(); err != nil {
		return result, err
	}
	return result, nil
}
