package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validateNativeCompactionIntent(ctx context.Context, q catalogReader, intent seam.NativeContextCompactionIntent) error {
	t, d := intent.Target, intent.Decision
	if !boundedIdentity(string(t.OperationID), 512) || !boundedIdentity(string(intent.ReservedCheckpointID), 512) || intent.CreatedAt.IsZero() ||
		d.Mode != seam.ContinuationResume || d.Session == nil || !validNativeSession(*d.Session) ||
		d.SourceHead != t.HeadID || d.SourceGeneration != t.Generation || !boundedIdentity(string(d.SourceReceipt), 512) ||
		d.CredentialSource == "" || d.NativeHome.Validate() != nil {
		return admissionProtocol("native_compaction_intent_shape", "The accepted native compaction intent is incomplete.")
	}
	if err := validateNativeCompactionTarget(ctx, q, t, true); err != nil {
		return err
	}
	var acceptedRaw string
	if err := q.QueryRow(ctx, `SELECT accepted_json FROM dispatch_intents WHERE operation_id=?`, string(t.OperationID)).Scan(&acceptedRaw); err != nil {
		return err
	}
	var accepted seam.Accepted
	if len(acceptedRaw) > maxJournalPayload || json.Unmarshal([]byte(acceptedRaw), &accepted) != nil || accepted.ProviderSnapshot == nil {
		return admissionConflict("native_compaction_intent_dispatch", "The accepted dispatch lacks native compaction authority.")
	}
	var raw string
	err := q.QueryRow(ctx, `SELECT r.receipt_json FROM receipts r JOIN operations o ON o.operation_id=r.operation_id
		JOIN conversation_heads h ON h.conversation_id=o.conversation_id AND h.message_id=o.message_id
		WHERE r.receipt_id=? AND r.outcome='completed' AND o.state='completed' AND o.conversation_id=? AND h.head_id=? AND h.generation=?`,
		string(d.SourceReceipt), string(t.ConversationID), string(t.HeadID), t.Generation).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return admissionConflict("native_compaction_intent_source", "The source receipt is not the completed receipt for this accepted head.")
	}
	if err != nil {
		return err
	}
	if len(raw) > maxJournalPayload {
		return admissionProtocol("native_compaction_intent_receipt_bound", "The source receipt exceeds its storage bound.")
	}
	var rec seam.Receipt
	if json.Unmarshal([]byte(raw), &rec) != nil || rec.ReceiptID != d.SourceReceipt || rec.ProviderSession == nil || rec.ActualBinding == nil ||
		rec.Continuation == nil || rec.Continuation.CredentialSource != d.CredentialSource || rec.NativeHome != d.NativeHome ||
		accepted.ProviderSnapshot.NativeHome != d.NativeHome || accepted.ProviderSnapshot.CredentialReferenceID != credentialID(rec.CredentialReferenceID) ||
		!seam.SameNativeSelection(accepted.SelectedBinding, *rec.ActualBinding) ||
		!seam.SameNativeRouteModelSelection(accepted.SelectedRouteModel, rec.ActualRouteModel) {
		return admissionConflict("native_compaction_intent_authority", "The accepted source, account, home, route, or credential do not match.")
	}
	previous := *rec.ProviderSession
	var priorRaw string
	err = q.QueryRow(ctx, `SELECT checkpoint_json FROM conversation_native_context_checkpoints WHERE conversation_id=? AND head_id=? AND generation=? AND source_receipt_id=? ORDER BY created_at DESC,checkpoint_id DESC LIMIT 1`,
		string(t.ConversationID), string(t.HeadID), t.Generation, string(d.SourceReceipt)).Scan(&priorRaw)
	if err == nil {
		var prior seam.NativeContextCheckpoint
		if len(priorRaw) > maxNativeContextCheckpointJSON || json.Unmarshal([]byte(priorRaw), &prior) != nil {
			return admissionProtocol("native_compaction_intent_prior", "The prior native context checkpoint is malformed.")
		}
		previous = prior.Observation.Session
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !reflect.DeepEqual(*d.Session, previous) {
		return admissionConflict("native_compaction_intent_session", "The compaction intent does not name the qualified native session tip.")
	}
	return nil
}
