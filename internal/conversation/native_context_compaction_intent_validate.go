package conversation

import (
	"context"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateNativeCompactionIntent checks the intent's shape, the accepted
// dispatch's native authority, the source receipt of the head, and that the
// intent names the qualified native session tip.
func validateNativeCompactionIntent(ctx context.Context, _ catalogReader, intent seam.NativeContextCompactionIntent) error {
	t, d := intent.Target, intent.Decision
	if !boundedIdentity(string(t.OperationID), 512) || !boundedIdentity(string(intent.ReservedCheckpointID), 512) || intent.CreatedAt.IsZero() ||
		d.Mode != seam.ContinuationResume || d.Session == nil || !validNativeSession(*d.Session) ||
		d.SourceHead != t.HeadID || d.SourceGeneration != t.Generation || !boundedIdentity(string(d.SourceReceipt), 512) ||
		d.CredentialSource == "" || d.NativeHome.Validate() != nil {
		return admissionProtocol("native_compaction_intent_shape", "The accepted native compaction intent is incomplete.")
	}
	if err := validateNativeCompactionTarget(ctx, nil, t, true); err != nil {
		return err
	}
	accepted, err := acceptedDispatchOf(ctx, t.OperationID)
	if err != nil {
		return err
	}
	if accepted.ProviderSnapshot == nil {
		return admissionConflict("native_compaction_intent_dispatch", "The accepted dispatch lacks native compaction authority.")
	}
	rec, err := completedHeadReceipt(ctx, t.ConversationID, t.HeadID, t.Generation, d.SourceReceipt)
	if err != nil {
		return err
	}
	if rec.ReceiptID != d.SourceReceipt || rec.ProviderSession == nil || rec.ActualBinding == nil ||
		rec.Continuation == nil || rec.Continuation.CredentialSource != d.CredentialSource || rec.NativeHome != d.NativeHome ||
		accepted.ProviderSnapshot.NativeHome != d.NativeHome || accepted.ProviderSnapshot.CredentialReferenceID != credentialID(rec.CredentialReferenceID) ||
		!seam.SameNativeSelection(accepted.SelectedBinding, *rec.ActualBinding) ||
		!seam.SameNativeRouteModelSelection(accepted.SelectedRouteModel, rec.ActualRouteModel) {
		return admissionConflict("native_compaction_intent_authority", "The accepted source, account, home, route, or credential do not match.")
	}
	previous := *rec.ProviderSession
	if tip := latestCheckpointOfSource(t.ConversationID, t.HeadID, t.Generation, d.SourceReceipt); tip != nil {
		previous = tip.Observation.Session
	}
	if !reflect.DeepEqual(*d.Session, previous) {
		return admissionConflict("native_compaction_intent_session", "The compaction intent does not name the qualified native session tip.")
	}
	return nil
}

func latestCheckpointOfSource(conversation, head seam.OpaqueID, generation int, source seam.OpaqueID) *seam.NativeContextCheckpoint {
	live.mu.Lock()
	defer live.mu.Unlock()
	var best *seam.NativeContextCheckpoint
	for i := range live.checkpoints {
		c := &live.checkpoints[i]
		if c.ConversationID == conversation && c.HeadID == head && c.Generation == generation && c.SourceReceiptID == source &&
			(best == nil || !c.CreatedAt.Before(best.CreatedAt)) {
			best = c
		}
	}
	if best == nil {
		return nil
	}
	copy := *best
	return &copy
}
