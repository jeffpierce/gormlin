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

const nativeCatalogAction = "native_refresh"

func nativeCatalogOwner(cmd seam.NativeCatalogCommand) seam.CatalogActionOwner {
	return seam.CatalogActionOwner{CommandID: cmd.CommandID, Endpoint: cmd.Endpoint}
}

func (s *Store) RefreshNativeCatalog(ctx context.Context, cmd seam.NativeCatalogCommand, snapshot seam.NativeCatalogSnapshot) (seam.ConversationMutation, error) {
	owner := nativeCatalogOwner(cmd)
	return s.catalogAction(ctx, nativeCatalogAction, owner, cmd, func(ctx context.Context, tx *ledger.WriteTx, result *seam.ConversationMutation) error {
		switch cmd.Action {
		case "prepare":
			return s.prepareNativeCatalogTx(ctx, tx, cmd, snapshot, result)
		case "cancel":
			return s.cancelNativeCatalogTx(ctx, tx, cmd, result)
		default:
			return catalogError(seam.CodeProtocolUnqualified, "native_refresh_action", "The native catalog refresh action is invalid.")
		}
	})
}

func (s *Store) LoadNativeCatalogAction(ctx context.Context, cmd seam.NativeCatalogCommand) (*seam.ConversationMutation, error) {
	owner := nativeCatalogOwner(cmd)
	digest, err := actionDigest(nativeCatalogAction, owner, cmd)
	if err != nil {
		return nil, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	var previousDigest, previousJSON, previousAction string
	err = tx.QueryRow(ctx, `SELECT request_digest,result_json,action FROM conversation_actions WHERE command_id=?`, string(cmd.CommandID)).
		Scan(&previousDigest, &previousJSON, &previousAction)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if previousAction != nativeCatalogAction || previousDigest != digest {
		return nil, catalogError(seam.CodeConversationActionConflict, "command_changed", "This native catalog command already records a different action.")
	}
	var result seam.ConversationMutation
	if err := json.Unmarshal([]byte(previousJSON), &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *Store) prepareNativeCatalogTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.NativeCatalogCommand, snapshot seam.NativeCatalogSnapshot, result *seam.ConversationMutation) error {
	query := cmd.NativeCatalogQuery
	candidate, err := qualifyNativeCatalogTx(ctx, tx, query, snapshot)
	if err != nil {
		return err
	}
	if cmd.ExpectedFingerprint == "" || cmd.ExpectedFingerprint != candidate.fingerprint {
		return nativeCatalogStale("fingerprint_changed", "The native catalog changed; inspect it again before preparing refresh.")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(ctx, `UPDATE native_catalog_refreshes SET state='superseded',terminal_at=? WHERE conversation_id=? AND state='pending'`, now, string(cmd.ConversationID)); err != nil {
		return err
	}
	ref := seam.NativeCatalogRefreshRef{CommandID: cmd.CommandID, ReceiptID: result.ReceiptID, SourceReceiptID: candidate.sourceReceipt, SourceSessionID: candidate.sourceSession, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Snapshot: snapshot}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO native_catalog_refreshes(command_id,receipt_id,conversation_id,attachment_id,attachment_revision,endpoint_id,endpoint_generation,expected_head_id,expected_generation,snapshot_json,fingerprint,source_receipt_id,source_session_id,state,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'pending',?)`,
		string(ref.CommandID), string(ref.ReceiptID), string(cmd.ConversationID), string(cmd.AttachmentID), cmd.AttachmentRevision,
		string(cmd.Endpoint.EndpointID), cmd.Endpoint.Generation, string(cmd.ExpectedHeadID), cmd.ExpectedGeneration, string(raw), candidate.fingerprint,
		string(ref.SourceReceiptID), ref.SourceSessionID, now); err != nil {
		return err
	}
	providerEffect := false
	result.ProviderEffect = &providerEffect
	result.Conversation, result.Attachment = candidate.conversation, &candidate.attachment
	result.NativeRefresh = &seam.NativeCatalogRefreshState{NativeCatalogRefreshRef: ref, State: "pending"}
	return nil
}

func (s *Store) cancelNativeCatalogTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.NativeCatalogCommand, result *seam.ConversationMutation) error {
	if cmd.RefreshCommandID == "" {
		return nativeCatalogStale("refresh_command_missing", "The pending native catalog refresh command is required.")
	}
	var ref seam.NativeCatalogRefreshRef
	var conversationID, attachmentID, endpointID, sourceReceipt, sourceSession, snapshotJSON, state string
	var attachmentRevision, endpointGeneration, generation int64
	err := tx.QueryRow(ctx, `SELECT receipt_id,conversation_id,attachment_id,attachment_revision,endpoint_id,endpoint_generation,expected_head_id,expected_generation,snapshot_json,source_receipt_id,source_session_id,state
		FROM native_catalog_refreshes WHERE command_id=?`, string(cmd.RefreshCommandID)).
		Scan(&ref.ReceiptID, &conversationID, &attachmentID, &attachmentRevision, &endpointID, &endpointGeneration,
			&ref.HeadID, &generation, &snapshotJSON, &sourceReceipt, &sourceSession, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return nativeCatalogStale("refresh_missing", "The pending native catalog refresh no longer exists.")
	}
	if err != nil {
		return err
	}
	if state != "pending" {
		return nativeCatalogStale("refresh_not_pending", "The pending native catalog refresh is no longer pending.")
	}
	if conversationID != string(cmd.ConversationID) {
		return nativeCatalogStale("refresh_conversation", "The pending native catalog refresh belongs to another conversation.")
	}
	if _, err := validateAttachmentTx(ctx, tx, cmd.AttachmentCoordinate); err != nil {
		return err
	}
	var originalPrincipal seam.OpaqueID
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM surface_endpoints WHERE endpoint_id=? AND endpoint_generation=?`, endpointID, endpointGeneration).Scan(&originalPrincipal); err != nil {
		return err
	}
	if originalPrincipal == "" || originalPrincipal != cmd.Endpoint.PrincipalID {
		return catalogError(seam.CodeAttachmentStale, "refresh_principal", "The pending native catalog refresh belongs to another principal.")
	}
	if err := json.Unmarshal([]byte(snapshotJSON), &ref.Snapshot); err != nil {
		return err
	}
	ref.CommandID, ref.SourceReceiptID, ref.SourceSessionID = cmd.RefreshCommandID, seam.OpaqueID(sourceReceipt), sourceSession
	ref.Generation = int(generation)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	updated, err := tx.Exec(ctx, `UPDATE native_catalog_refreshes SET state='cancelled',terminal_at=? WHERE command_id=? AND state='pending'`, now, string(cmd.RefreshCommandID))
	if err != nil {
		return err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return nativeCatalogStale("refresh_race", "The pending native catalog refresh changed before cancellation.")
	}
	conversation, err := coordinateTx(ctx, tx, cmd.ConversationID)
	if err != nil {
		return err
	}
	attachment, err := scanAttachment(tx.QueryRow(ctx, `SELECT `+attachmentColumns+` FROM conversation_attachments WHERE attachment_id=?`, string(cmd.AttachmentID)))
	if err != nil {
		return err
	}
	ref.ReceiptID = seam.OpaqueID(string(ref.ReceiptID))
	result.Conversation, result.Attachment = conversation, &attachment
	result.NativeRefresh = &seam.NativeCatalogRefreshState{NativeCatalogRefreshRef: ref, State: "cancelled"}
	providerEffect := false
	result.ProviderEffect = &providerEffect
	_ = attachmentID
	return nil
}
