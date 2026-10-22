package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxNativeContextCheckpointJSON = 128 << 10

func validateNativeContextCheckpoint(ctx context.Context, q catalogReader, target seam.ContextCheckpointTarget, cp seam.NativeContextCheckpoint, requireCreatorOperation bool) error {
	if cp.ID == "" || cp.SourceReceiptID == "" || cp.CreatedByOperationID == "" || cp.CreatedAt.IsZero() ||
		cp.ConversationID != target.ConversationID || cp.HeadID != target.HeadID || cp.Generation != target.Generation ||
		(requireCreatorOperation && cp.CreatedByOperationID != target.OperationID) || !validNativeSession(cp.SourceSession) ||
		!validNativeSession(cp.Observation.Session) || !boundedIdentity(cp.Observation.ItemID, 512) || cp.Observation.ObservedAt.IsZero() ||
		cp.Observation.Session.ProviderSessionID != cp.SourceSession.ProviderSessionID ||
		cp.Observation.Session.ProviderTurnID == cp.SourceSession.ProviderTurnID {
		return admissionProtocol("native_context_checkpoint_shape", "The native context checkpoint identity or provider observation is invalid.")
	}
	var creatorRevision uint64
	if err := q.QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?`, string(cp.CreatedByOperationID)).Scan(&creatorRevision); err != nil {
		return err
	}
	creatorTarget := seam.ContextCheckpointTarget{ConversationID: cp.ConversationID, HeadID: cp.HeadID, Generation: cp.Generation,
		OperationID: cp.CreatedByOperationID, WorkingRevision: creatorRevision}
	if err := validateCheckpointTarget(ctx, q, creatorTarget, false); err != nil {
		return err
	}
	var acceptedRaw string
	if err := q.QueryRow(ctx, `SELECT accepted_json FROM dispatch_intents WHERE operation_id=? AND conversation_id=? AND expected_head_id=? AND expected_generation=?`,
		string(cp.CreatedByOperationID), string(cp.ConversationID), string(cp.HeadID), cp.Generation).Scan(&acceptedRaw); err != nil {
		return err
	}
	var accepted seam.Accepted
	if len(acceptedRaw) > maxJournalPayload || json.Unmarshal([]byte(acceptedRaw), &accepted) != nil || accepted.State != seam.AcceptanceAccepted {
		return admissionConflict("native_context_checkpoint_dispatch", "The native checkpoint creator is not the accepted dispatch for this head.")
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT r.receipt_json FROM receipts r JOIN operations o ON o.operation_id=r.operation_id
		JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=o.message_id
		WHERE r.receipt_id=? AND r.outcome='completed' AND o.state='completed' AND o.conversation_id=? AND h.head_id=? AND h.generation=?`,
		string(cp.SourceReceiptID), string(target.ConversationID), string(target.HeadID), target.Generation).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionConflict("native_context_checkpoint_source", "The source receipt is not the completed receipt for this exact conversation head.")
	}
	if err != nil {
		return err
	}
	if len(raw) > maxJournalPayload {
		return admissionProtocol("native_context_checkpoint_receipt_bound", "The source receipt exceeds its storage bound.")
	}
	var receipt seam.Receipt
	if json.Unmarshal([]byte(raw), &receipt) != nil || receipt.Outcome != seam.OutcomeCompleted || receipt.ReceiptID != cp.SourceReceiptID ||
		receipt.ProviderSession == nil || receipt.ActualBinding == nil || receipt.ActualBinding.ExecutionMode != seam.ExecutionModeNativeAgent ||
		receipt.NativeHome.Validate() != nil || receipt.Continuation == nil || receipt.Continuation.NativeHome != receipt.NativeHome ||
		receipt.NativeHome.AccountID != receipt.ActualBinding.AccountID || !seam.SameNativeSelection(accepted.SelectedBinding, *receipt.ActualBinding) ||
		!seam.SameNativeRouteModelSelection(accepted.SelectedRouteModel, receipt.ActualRouteModel) ||
		string(receipt.Causal.ConversationID) != string(target.ConversationID) {
		return admissionConflict("native_context_checkpoint_authority", "The source receipt does not match the accepted native route, account, home, or head.")
	}
	if accepted.ProviderSnapshot == nil || receipt.CredentialReferenceID == nil || *receipt.CredentialReferenceID == "" ||
		accepted.ProviderSnapshot.NativeHome != receipt.NativeHome ||
		accepted.ProviderSnapshot.CredentialReferenceID != credentialID(receipt.CredentialReferenceID) ||
		accepted.ProviderSnapshot.CredentialGeneration <= 0 {
		return admissionConflict("native_context_checkpoint_credential", "The accepted source and receipt do not name the same native credential authority.")
	}
	previous := receipt.ProviderSession
	var previousRaw string
	err = q.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_native_context_checkpoints WHERE conversation_id=? AND head_id=? AND generation=? AND source_receipt_id=? AND checkpoint_id<>? AND created_at<? ORDER BY created_at DESC,checkpoint_id DESC LIMIT 1`,
		string(target.ConversationID), string(target.HeadID), target.Generation, string(cp.SourceReceiptID), string(cp.ID), cp.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")).Scan(&previousRaw)
	if err == nil {
		var prior seam.NativeContextCheckpoint
		if len(previousRaw) > maxNativeContextCheckpointJSON || json.Unmarshal([]byte(previousRaw), &prior) != nil {
			return admissionProtocol("native_context_checkpoint_prior", "The prior native context checkpoint is malformed.")
		}
		previous = &prior.Observation.Session
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !reflect.DeepEqual(cp.SourceSession, *previous) {
		return admissionConflict("native_context_checkpoint_session", "The source session is not the completed receipt session or prior checkpoint observation for this head.")
	}
	return nil
}

func validNativeSession(session seam.ProviderSession) bool {
	return strings.TrimSpace(session.ProviderSessionID) != "" && strings.TrimSpace(session.ProviderTurnID) != "" && len(session.ProviderSessionID) <= 512 && len(session.ProviderTurnID) <= 512
}

func credentialID(id *seam.CredentialReferenceID) seam.CredentialReferenceID {
	if id == nil {
		return ""
	}
	return *id
}
