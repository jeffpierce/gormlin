package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeCatalogQuerier interface {
	catalogReader
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

type nativeCatalogCandidate struct {
	conversation  seam.ConversationCoordinate
	attachment    seam.ConversationAttachment
	sourceReceipt seam.OpaqueID
	sourceSession string
	fingerprint   string
}

func (s *Store) InspectNativeCatalog(ctx context.Context, query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot) (offer seam.NativeCatalogOffer, err error) {
	offer.Conversation = seam.ConversationCoordinate{ConversationID: query.ConversationID}
	offer.Snapshot, offer.ProviderEffect = snapshot, false
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return offer, err
	}
	defer tx.Close()
	offer.Conversation, err = coordinateTx(ctx, tx, query.ConversationID)
	if err != nil {
		return offer, err
	}
	candidate, qualifyErr := qualifyNativeCatalogTx(ctx, tx, query, snapshot)
	if qualifyErr == nil {
		offer.Available, offer.Reason = true, "Ready to prepare a native tool refresh."
		offer.Fingerprint, offer.SourceReceiptID, offer.SourceSessionID = candidate.fingerprint, candidate.sourceReceipt, candidate.sourceSession
	} else {
		var typed seam.TypedError
		if errors.As(qualifyErr, &typed) {
			offer.Reason = typed.Message
		} else {
			return offer, qualifyErr
		}
	}
	offer.Refresh, err = latestNativeCatalogRefreshTx(ctx, tx, query.ConversationID)
	if err != nil {
		return offer, err
	}
	if offer.Refresh != nil && offer.Refresh.State == "pending" {
		offer.PendingStale = qualifyErr != nil || offer.Refresh.HeadID != query.ExpectedHeadID ||
			offer.Refresh.Generation != query.ExpectedGeneration || !sameNativeCatalogSnapshot(offer.Refresh.Snapshot, snapshot)
		if qualifyErr == nil && (offer.Refresh.SourceReceiptID != candidate.sourceReceipt || offer.Refresh.SourceSessionID != candidate.sourceSession) {
			offer.PendingStale = true
		}
		if qualifyErr == nil {
			stored, readErr := loadNativeCatalogRefreshByCommandTx(ctx, tx, offer.Refresh.CommandID)
			if readErr != nil {
				return offer, readErr
			}
			offer.PendingStale = offer.PendingStale || stored.fingerprint != candidate.fingerprint
		}
		if offer.PendingStale {
			offer.Reason = "A prior native tool refresh is stale; prepare a fresh refresh."
		}
	}
	return offer, nil
}
func (s *Store) LoadNativeCatalogRefresh(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, snapshot seam.NativeCatalogSnapshot) (*seam.NativeCatalogRefreshRef, error) {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return nil, nil
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	stored, err := loadNativeCatalogRefreshByConversationTx(ctx, tx, cmd.ConversationID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stored.state == "" {
		return nil, nil
	}
	if stored.state != "pending" {
		return nil, nativeCatalogStale("refresh_not_pending", "The prepared native catalog refresh is no longer pending.")
	}
	if err := validateAcceptedNativeCatalogSnapshot(accepted, snapshot); err != nil {
		return nil, err
	}
	query := nativeCatalogQueryForCommand(cmd, snapshot)
	candidate, err := qualifyNativeCatalogTx(ctx, tx, query, snapshot)
	if err != nil {
		return nil, err
	}
	if err := validateNativeCatalogRefreshRef(stored.ref, candidate, cmd, snapshot); err != nil {
		return nil, err
	}
	if err := validateStoredNativeCatalogRefresh(stored, candidate, cmd); err != nil {
		return nil, err
	}
	if err := validateNativeCatalogRefreshPrincipalTx(ctx, tx, stored, cmd.Origin.Endpoint); err != nil {
		return nil, err
	}
	if accepted.NativeCatalogRefresh != nil {
		ref := *accepted.NativeCatalogRefresh
		if err := validateNativeCatalogRefreshRef(ref, candidate, cmd, snapshot); err != nil {
			return nil, err
		}
		if ref.CommandID != stored.ref.CommandID || ref.ReceiptID != stored.ref.ReceiptID ||
			ref.SourceReceiptID != stored.ref.SourceReceiptID || ref.SourceSessionID != stored.ref.SourceSessionID ||
			!sameNativeCatalogSnapshot(ref.Snapshot, stored.ref.Snapshot) {
			return nil, nativeCatalogStale("refresh_reference_changed", "The prepared native catalog refresh changed before dispatch.")
		}
		return &ref, nil
	}
	ref := stored.ref
	return &ref, nil
}
func nativeCatalogFingerprint(query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot, receiptID seam.OpaqueID, sessionID string) (string, error) {
	snapshot.RouteModel.ObservationID = ""
	snapshot.RouteModel.ObservationAt = time.Time{}
	snapshot.RouteModel.ObservationProvenance = ""
	snapshot.RouteModel.Capabilities = nil
	if snapshot.RouteModel.RouteModelIntent.Complete() {
		query.ModelBindingID = ""
		query.RouteModel = snapshot.RouteModel.RouteModelIntent
		query.RouteModel.ObservationID = ""
	}
	attachment := map[string]any{"endpoint": query.Endpoint, "attachment_id": query.AttachmentID, "attachment_revision": query.AttachmentRevision, "conversation_id": query.ConversationID}
	head := map[string]any{"head_id": query.ExpectedHeadID, "generation": query.ExpectedGeneration}
	body, err := json.Marshal(map[string]any{"attachment": attachment, "head": head, "snapshot": snapshot, "source_receipt_id": receiptID, "source_session_id": sessionID})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func sameNativeCatalogBinding(a, b seam.BindingCoordinate) bool {
	return a.ModelBindingID == b.ModelBindingID && a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode
}

func nativeCatalogQueryForCommand(cmd seam.SendCommand, snapshot seam.NativeCatalogSnapshot) seam.NativeCatalogQuery {
	return seam.NativeCatalogQuery{AttachmentCoordinate: cmd.Origin.AttachmentCoordinate, ExpectedHeadID: cmd.ConversationHeadID, ExpectedGeneration: cmd.ExpectedConversationGeneration, ModelBindingID: snapshot.Binding.ModelBindingID, RouteModel: snapshot.RouteModel.RouteModelIntent}
}

func validateNativeCatalogRefreshRef(ref seam.NativeCatalogRefreshRef, candidate nativeCatalogCandidate, cmd seam.SendCommand, snapshot seam.NativeCatalogSnapshot) error {
	if ref.CommandID == "" || ref.ReceiptID == "" || !sameNativeCatalogSnapshot(ref.Snapshot, snapshot) ||
		ref.SourceReceiptID != candidate.sourceReceipt || ref.SourceSessionID != candidate.sourceSession ||
		ref.HeadID != cmd.ConversationHeadID || ref.Generation != cmd.ExpectedConversationGeneration ||
		candidate.attachment.AttachmentID != cmd.Origin.AttachmentID || candidate.attachment.Revision != cmd.Origin.AttachmentRevision {
		return nativeCatalogStale("refresh_coordinates", "The prepared native catalog refresh no longer matches this send.")
	}
	return nil
}

func latestNativeCatalogRefreshTx(ctx context.Context, q catalogReader, conversationID seam.OpaqueID) (*seam.NativeCatalogRefreshState, error) {
	var state seam.NativeCatalogRefreshState
	var raw, status string
	var operation sql.NullString
	err := q.QueryRow(ctx, `SELECT command_id,receipt_id,source_receipt_id,source_session_id,
		expected_head_id,expected_generation,snapshot_json,state,operation_id
		FROM native_catalog_refreshes WHERE conversation_id=? ORDER BY rowid DESC LIMIT 1`, string(conversationID)).
		Scan(&state.CommandID, &state.ReceiptID, &state.SourceReceiptID, &state.SourceSessionID, &state.HeadID, &state.Generation, &raw, &status, &operation)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &state.Snapshot); err != nil {
		return nil, err
	}
	state.State = status
	if operation.Valid {
		state.OperationID = seam.OpaqueID(operation.String)
	}
	return &state, nil
}

func nativeCatalogUnavailable(reason, message string) error {
	return seam.TypedError{Code: seam.CodeNativeCatalogUnavailable, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}

func nativeCatalogStale(reason, message string) error {
	return seam.TypedError{Code: seam.CodeNativeCatalogStale, Phase: seam.PhaseValidation, Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: reason}}
}
