package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxNativeContextCheckpointJSON = 128 << 10

// validateNativeContextCheckpoint checks a checkpoint's shape, that its source
// is the completed receipt of this exact head, that the accepted native route,
// home and credential agree with that receipt, and that its source session is
// the receipt's session or the prior checkpoint's observation for this source.
func validateNativeContextCheckpoint(ctx context.Context, _ catalogReader, target seam.ContextCheckpointTarget, cp seam.NativeContextCheckpoint, requireCreatorOperation bool) error {
	if cp.ID == "" || cp.SourceReceiptID == "" || cp.CreatedByOperationID == "" || cp.CreatedAt.IsZero() ||
		cp.ConversationID != target.ConversationID || cp.HeadID != target.HeadID || cp.Generation != target.Generation ||
		(requireCreatorOperation && cp.CreatedByOperationID != target.OperationID) || !validNativeSession(cp.SourceSession) ||
		!validNativeSession(cp.Observation.Session) || !boundedIdentity(cp.Observation.ItemID, 512) || cp.Observation.ObservedAt.IsZero() ||
		cp.Observation.Session.ProviderSessionID != cp.SourceSession.ProviderSessionID ||
		cp.Observation.Session.ProviderTurnID == cp.SourceSession.ProviderTurnID {
		return admissionProtocol("native_context_checkpoint_shape", "The native context checkpoint identity or provider observation is invalid.")
	}
	accepted, err := acceptedDispatchOf(ctx, cp.CreatedByOperationID)
	if err != nil {
		return err
	}
	if accepted.State != seam.AcceptanceAccepted {
		return admissionConflict("native_context_checkpoint_dispatch", "The native checkpoint creator is not the accepted dispatch for this head.")
	}
	head, count, err := completedHeadReceiptAt(ctx, string(target.ConversationID), string(target.HeadID))
	if err != nil {
		return err
	}
	if count != 1 || int(head.generation) != target.Generation || head.receiptID != string(cp.SourceReceiptID) {
		return admissionConflict("native_context_checkpoint_source", "The source receipt is not the completed receipt for this exact conversation head.")
	}
	if len(head.raw) > maxJournalPayload {
		return admissionProtocol("native_context_checkpoint_receipt_bound", "The source receipt exceeds its storage bound.")
	}
	var receipt seam.Receipt
	if json.Unmarshal([]byte(head.raw), &receipt) != nil || receipt.Outcome != seam.OutcomeCompleted || receipt.ReceiptID != cp.SourceReceiptID ||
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
	if prior := priorCheckpointBefore(cp); prior != nil {
		previous = &prior.Observation.Session
	}
	if !reflect.DeepEqual(cp.SourceSession, *previous) {
		return admissionConflict("native_context_checkpoint_session", "The source session is not the completed receipt session or prior checkpoint observation for this head.")
	}
	return nil
}

// priorCheckpointBefore is the newest other checkpoint on the same head and
// source receipt created before cp.
func priorCheckpointBefore(cp seam.NativeContextCheckpoint) *seam.NativeContextCheckpoint {
	live.mu.Lock()
	defer live.mu.Unlock()
	var best *seam.NativeContextCheckpoint
	for i := range live.checkpoints {
		c := &live.checkpoints[i]
		if c.ID == cp.ID || c.ConversationID != cp.ConversationID || c.HeadID != cp.HeadID || c.Generation != cp.Generation ||
			c.SourceReceiptID != cp.SourceReceiptID || !c.CreatedAt.Before(cp.CreatedAt) {
			continue
		}
		if best == nil || c.CreatedAt.After(best.CreatedAt) {
			best = c
		}
	}
	if best == nil {
		return nil
	}
	copy := *best
	return &copy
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
