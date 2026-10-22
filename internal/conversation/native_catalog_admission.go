package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeCatalogStoredRefresh struct {
	ref                seam.NativeCatalogRefreshRef
	conversationID     seam.OpaqueID
	attachmentID       seam.OpaqueID
	attachmentRev      int64
	endpoint           seam.SurfaceEndpoint
	expectedHeadID     seam.OpaqueID
	expectedGeneration int
	fingerprint        string
	state              string
	operationID        seam.OpaqueID
}

func (s *Store) consumeNativeCatalogRefreshTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return nil
	}
	if accepted.NativeCatalogRefresh == nil {
		var pending int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM native_catalog_refreshes WHERE conversation_id=? AND state='pending'`, string(cmd.ConversationID)).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return nativeCatalogStale("refresh_reference_missing", "A prepared native catalog refresh must be explicitly attached to this send.")
		}
		return nil
	}
	ref := *accepted.NativeCatalogRefresh
	if err := validateAcceptedNativeCatalogSnapshot(accepted, ref.Snapshot); err != nil {
		return err
	}
	revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
	if err != nil || revision == 0 || revision != ref.Snapshot.ConfigRevision {
		return nativeCatalogStale("refresh_config_changed", "The prepared native catalog refresh configuration changed before dispatch.")
	}
	query := nativeCatalogQueryForCommand(cmd, ref.Snapshot)
	candidate, err := qualifyNativeCatalogTx(ctx, tx, query, ref.Snapshot)
	if err != nil {
		return err
	}
	if err := validateNativeCatalogRefreshRef(ref, candidate, cmd, ref.Snapshot); err != nil {
		return err
	}
	stored, err := loadNativeCatalogRefreshByCommandTx(ctx, tx, ref.CommandID)
	if err != nil {
		return err
	}
	if !sameNativeCatalogRefreshRef(stored.ref, ref) {
		return nativeCatalogStale("refresh_reference_changed", "The prepared refresh no longer matches its accepted reference.")
	}
	if stored.state != "pending" {
		return nativeCatalogStale("refresh_not_pending", "The prepared native catalog refresh is no longer pending.")
	}
	if err := validateStoredNativeCatalogRefresh(stored, candidate, cmd); err != nil {
		return err
	}
	if err := validateNativeCatalogRefreshPrincipalTx(ctx, tx, stored, cmd.Origin.Endpoint); err != nil {
		return err
	}
	updated, err := tx.Exec(ctx, `UPDATE native_catalog_refreshes SET state='consumed',operation_id=?,terminal_at=? WHERE command_id=? AND state='pending'`,
		string(accepted.OperationID), time.Now().UTC().Format(time.RFC3339Nano), string(ref.CommandID))
	if err != nil {
		return err
	}
	count, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return nativeCatalogStale("refresh_race", "The prepared native catalog refresh changed before dispatch.")
	}
	return nil
}

func loadNativeCatalogRefreshByCommandTx(ctx context.Context, q catalogReader, commandID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	return scanNativeCatalogRefresh(q.QueryRow(ctx, `SELECT command_id,receipt_id,conversation_id,attachment_id,attachment_revision,endpoint_id,endpoint_generation,expected_head_id,expected_generation,snapshot_json,fingerprint,source_receipt_id,source_session_id,state,operation_id
		FROM native_catalog_refreshes WHERE command_id=?`, string(commandID)))
}

func loadNativeCatalogRefreshByConversationTx(ctx context.Context, q catalogReader, conversationID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	return scanNativeCatalogRefresh(q.QueryRow(ctx, `SELECT command_id,receipt_id,conversation_id,attachment_id,attachment_revision,endpoint_id,endpoint_generation,expected_head_id,expected_generation,snapshot_json,fingerprint,source_receipt_id,source_session_id,state,operation_id
		FROM native_catalog_refreshes WHERE conversation_id=? AND state='pending' ORDER BY rowid DESC LIMIT 1`, string(conversationID)))
}

func scanNativeCatalogRefresh(row *sql.Row) (nativeCatalogStoredRefresh, error) {
	var stored nativeCatalogStoredRefresh
	var snapshotJSON, endpointID, sourceReceipt, sourceSession string
	var endpointGeneration int64
	var operationNull sql.NullString
	err := row.Scan(&stored.ref.CommandID, &stored.ref.ReceiptID, &stored.conversationID, &stored.attachmentID, &stored.attachmentRev,
		&endpointID, &endpointGeneration, &stored.expectedHeadID, &stored.expectedGeneration, &snapshotJSON, &stored.fingerprint,
		&sourceReceipt, &sourceSession, &stored.state, &operationNull)
	if err != nil {
		return stored, err
	}
	stored.endpoint = seam.SurfaceEndpoint{EndpointID: seam.OpaqueID(endpointID), Generation: endpointGeneration}
	stored.ref.SourceReceiptID, stored.ref.SourceSessionID = seam.OpaqueID(sourceReceipt), sourceSession
	stored.ref.HeadID, stored.ref.Generation = stored.expectedHeadID, stored.expectedGeneration
	if err := json.Unmarshal([]byte(snapshotJSON), &stored.ref.Snapshot); err != nil {
		return stored, err
	}
	stored.operationID = seam.OpaqueID(operationNull.String)
	return stored, nil
}

func validateStoredNativeCatalogRefresh(stored nativeCatalogStoredRefresh, candidate nativeCatalogCandidate, cmd seam.SendCommand) error {
	if stored.conversationID != cmd.ConversationID || stored.attachmentID != cmd.Origin.AttachmentID ||
		stored.attachmentRev != cmd.Origin.AttachmentRevision || stored.endpoint.EndpointID != cmd.Origin.Endpoint.EndpointID || stored.endpoint.Generation != cmd.Origin.Endpoint.Generation ||
		stored.expectedHeadID != cmd.ConversationHeadID || stored.expectedGeneration != cmd.ExpectedConversationGeneration ||
		stored.fingerprint != candidate.fingerprint {
		return nativeCatalogStale("refresh_coordinates", "The prepared native catalog refresh no longer matches this send.")
	}
	return nil
}

func validateNativeCatalogRefreshPrincipalTx(ctx context.Context, q catalogReader, stored nativeCatalogStoredRefresh, endpoint seam.SurfaceEndpoint) error {
	var principal seam.OpaqueID
	err := q.QueryRow(ctx, `SELECT principal_id FROM surface_endpoints WHERE endpoint_id=? AND endpoint_generation=?`, string(stored.endpoint.EndpointID), stored.endpoint.Generation).Scan(&principal)
	if errors.Is(err, sql.ErrNoRows) {
		return catalogError(seam.CodeAttachmentStale, "refresh_endpoint_missing", "The native catalog refresh endpoint no longer exists.")
	}
	if err != nil {
		return err
	}
	if principal == "" || principal != endpoint.PrincipalID {
		return catalogError(seam.CodeAttachmentStale, "refresh_principal", "The native catalog refresh belongs to another principal.")
	}
	return nil
}

func validateAcceptedNativeCatalogSnapshot(accepted seam.Accepted, snapshot seam.NativeCatalogSnapshot) error {
	if accepted.SelectedBinding != snapshot.Binding || accepted.ProviderSnapshot == nil || accepted.ProviderSnapshot.NativeHome != snapshot.NativeHome ||
		!sameNativeCatalogAcceptedRoute(accepted.SelectedRouteModel, snapshot.RouteModel) {
		return nativeCatalogStale("accepted_snapshot_changed", "The accepted native catalog snapshot changed before dispatch.")
	}
	return nil
}

func sameNativeCatalogAcceptedRoute(accepted *seam.RouteModelCoordinate, snapshot seam.RouteModelCoordinate) bool {
	if accepted == nil {
		return snapshot == (seam.RouteModelCoordinate{})
	}
	return accepted.ProvenanceValid() && snapshot.ProvenanceValid() &&
		sameNativeCatalogRouteCoordinate(*accepted, snapshot)
}
