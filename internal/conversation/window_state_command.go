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

type windowStateIntent struct {
	Principal seam.OpaqueID   `json:"principal_id"`
	Window    seam.OpaqueID   `json:"window_id"`
	Tabs      []seam.OpaqueID `json:"tabs"`
	Active    *seam.OpaqueID  `json:"active_conversation_id"`
}

func (s *Store) SetWindowConversationState(ctx context.Context, endpoint seam.SurfaceEndpoint,
	command seam.WindowConversationStateCommand) (seam.WindowConversationStateReceipt, error) {
	if command.CommandID == "" {
		return seam.WindowConversationStateReceipt{}, errors.New("window conversation state requires a command ID")
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	defer tx.Rollback()
	previous, err := readWindowStateTx(ctx, tx, endpoint)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	digest, err := windowStateDigest(endpoint.PrincipalID, previous.WindowID, command)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	priorReceipt, priorDigest, found, err := readWindowStateCommand(ctx, tx, endpoint.PrincipalID, command.CommandID)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	if found {
		if priorReceipt.State.WindowID != previous.WindowID || priorDigest != digest {
			return seam.WindowConversationStateReceipt{}, catalogError(seam.CodeConversationActionConflict,
				"command_changed", "This command identity already records a different saved-tab update.")
		}
		if err = tx.Commit(); err != nil {
			return seam.WindowConversationStateReceipt{}, err
		}
		return priorReceipt, nil
	}
	if err = validateWindowStateCommand(ctx, tx, endpoint, previous, command); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	if err = writeWindowState(ctx, tx, command, previous.WindowID); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	now := time.Now().UTC()
	if err = updateSelectionProjection(ctx, tx, endpoint.PrincipalID, command.ActiveConversationID, now); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	state, err := readWindowStateTx(ctx, tx, endpoint)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	receipt := seam.WindowConversationStateReceipt{State: state, CommandID: command.CommandID, ReceiptID: seam.NewOpaqueID()}
	resultJSON, err := json.Marshal(receipt)
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_window_state_commands
		(principal_id,command_id,window_id,request_digest,receipt_id,result_json,created_at) VALUES(?,?,?,?,?,?,?)`,
		string(endpoint.PrincipalID), string(command.CommandID), string(previous.WindowID), digest, string(receipt.ReceiptID),
		string(resultJSON), now.Format(time.RFC3339Nano))
	if err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	if err = tx.Commit(); err != nil {
		return seam.WindowConversationStateReceipt{}, err
	}
	return receipt, nil
}

func windowStateDigest(principal, window seam.OpaqueID, command seam.WindowConversationStateCommand) (string, error) {
	intent := windowStateIntent{Principal: principal, Window: window, Active: command.ActiveConversationID}
	for _, tab := range command.Tabs {
		intent.Tabs = append(intent.Tabs, tab.ConversationID)
	}
	encoded, err := json.Marshal(intent)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:]), nil
}

func readWindowStateCommand(ctx context.Context, q windowStateReader, principal, commandID seam.OpaqueID) (seam.WindowConversationStateReceipt, string, bool, error) {
	var encoded, digest string
	err := q.QueryRow(ctx, `SELECT request_digest,result_json FROM conversation_window_state_commands WHERE principal_id=? AND command_id=?`,
		string(principal), string(commandID)).Scan(&digest, &encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return seam.WindowConversationStateReceipt{}, "", false, nil
	}
	if err != nil {
		return seam.WindowConversationStateReceipt{}, "", false, err
	}
	var receipt seam.WindowConversationStateReceipt
	if err = json.Unmarshal([]byte(encoded), &receipt); err != nil {
		return receipt, "", false, err
	}
	return receipt, digest, true, nil
}

func validateWindowStateCommand(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint,
	previous seam.WindowConversationState, command seam.WindowConversationStateCommand) error {
	prior := make(map[seam.OpaqueID]struct{}, len(previous.Tabs))
	for _, tab := range previous.Tabs {
		prior[tab.ConversationID] = struct{}{}
	}
	seen := make(map[seam.OpaqueID]struct{}, len(command.Tabs))
	for _, tab := range command.Tabs {
		if tab.ConversationID == "" {
			return errors.New("window conversation tab requires an exact conversation ID")
		}
		if _, duplicate := seen[tab.ConversationID]; duplicate {
			return errors.New("window conversation tab list contains a duplicate ID")
		}
		seen[tab.ConversationID] = struct{}{}
		if tab.AttachmentID == "" {
			if tab.AttachmentRevision != 0 {
				return errors.New("window conversation tab attachment revision has no attachment ID")
			}
			if _, retained := prior[tab.ConversationID]; !retained {
				return catalogError(seam.CodeAttachmentStale, "window_tab_unattached", "A new window tab requires its current open attachment.")
			}
			continue
		}
		if tab.AttachmentRevision <= 0 {
			return errors.New("window conversation tab attachment revision is invalid")
		}
		if _, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: endpoint,
			AttachmentID: tab.AttachmentID, AttachmentRevision: tab.AttachmentRevision,
			ConversationID: tab.ConversationID}); err != nil {
			return err
		}
	}
	if command.ActiveConversationID != nil {
		if _, ok := seen[*command.ActiveConversationID]; !ok {
			return errors.New("active conversation must be present in the saved tab list")
		}
	}
	return nil
}

func writeWindowState(ctx context.Context, tx *ledger.WriteTx, command seam.WindowConversationStateCommand, windowID seam.OpaqueID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM conversation_window_tabs WHERE window_id=?`, string(windowID)); err != nil {
		return err
	}
	for position, tab := range command.Tabs {
		if _, err := tx.Exec(ctx, `INSERT INTO conversation_window_tabs(window_id,position,conversation_id) VALUES(?,?,?)`,
			string(windowID), position, string(tab.ConversationID)); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	var activeID any
	if command.ActiveConversationID != nil {
		activeID = string(*command.ActiveConversationID)
	}
	_, err := tx.Exec(ctx, `UPDATE conversation_window_state SET revision=revision+1,initialized=1,active_conversation_id=?,updated_at=? WHERE window_id=?`,
		activeID, now.Format(time.RFC3339Nano), string(windowID))
	return err
}
