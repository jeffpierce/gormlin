package conversation

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func qualifyNativeCatalogTx(ctx context.Context, _ nativeCatalogQuerier, query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot) (nativeCatalogCandidate, error) {
	var candidate nativeCatalogCandidate
	if snapshot.ConfigRevision == 0 || query.ExpectedHeadID == "" || query.ExpectedGeneration < 0 ||
		!nativeCatalogSelectionValid(query, snapshot) ||
		snapshot.Tools.Digest == "" || snapshot.Tools.Count < 0 {
		return candidate, nativeCatalogUnavailable("snapshot_invalid", "The native tool catalog snapshot is unavailable.")
	}
	if err := snapshot.NativeHome.Validate(); err != nil {
		return candidate, nativeCatalogUnavailable("native_home_invalid", "The native host home is unavailable.")
	}
	attachment, err := validateAttachmentTx(ctx, nil, query.AttachmentCoordinate)
	if err != nil {
		return candidate, err
	}
	coordinate, err := coordinateTx(ctx, nil, query.ConversationID)
	if err != nil {
		return candidate, err
	}
	if coordinate.HeadID != query.ExpectedHeadID || coordinate.Generation != query.ExpectedGeneration {
		return candidate, nativeCatalogStale("head_changed", "The conversation head changed; prepare a fresh native catalog refresh.")
	}
	if len(pendingProviderAttempts(query.ConversationID)) != 0 {
		return candidate, nativeCatalogUnavailable("provider_attempt_pending", "An unresolved provider attempt blocks native catalog refresh.")
	}
	active, err := activeDispatchFor(ctx, query.ConversationID)
	if err != nil {
		return candidate, err
	}
	if active {
		return candidate, nativeCatalogUnavailable("dispatch_active", "An active dispatch blocks native catalog refresh.")
	}
	head, count, err := completedHeadReceiptAt(ctx, string(query.ConversationID), string(query.ExpectedHeadID))
	if err != nil {
		return candidate, err
	}
	if count != 1 || int(head.generation) != query.ExpectedGeneration {
		return candidate, nativeCatalogUnavailable("completed_native_receipt_missing", "The exact completed native receipt is unavailable.")
	}
	configRevision, receiptID, raw := head.configRevision, head.receiptID, head.raw
	if configRevision <= 0 {
		return candidate, nativeCatalogUnavailable("receipt_config_invalid", "The completed native receipt has no valid configuration revision.")
	}
	activeRevision, err := activeConfigRevision(ctx)
	if err != nil {
		return candidate, err
	}
	if activeRevision == 0 || activeRevision != snapshot.ConfigRevision {
		return candidate, nativeCatalogStale("config_changed", "The active configuration changed; prepare a fresh native catalog refresh.")
	}
	var receipt seam.Receipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return candidate, nativeCatalogUnavailable("receipt_invalid", "The exact completed native receipt is invalid.")
	}
	if receipt.Outcome != seam.OutcomeCompleted || receipt.ReceiptID != seam.OpaqueID(receiptID) || receipt.NativeHome != snapshot.NativeHome || string(receipt.Causal.ConversationID) != string(query.ConversationID) {
		return candidate, nativeCatalogUnavailable("native_receipt_unqualified", "The completed receipt is not qualified for this native home.")
	}
	if receipt.NativeHome.Validate() != nil || receipt.Continuation == nil || receipt.Continuation.NativeHome != snapshot.NativeHome {
		return candidate, nativeCatalogUnavailable("native_home_unqualified", "The completed native receipt has no qualified native continuation home.")
	}
	if receipt.ProviderSession == nil || receipt.ProviderSession.ProviderSessionID == "" || receipt.ProviderSession.ProviderTurnID == "" {
		return candidate, nativeCatalogUnavailable("native_session_incomplete", "The completed native session is incomplete.")
	}
	if receipt.ActualBinding == nil || receipt.ActualBinding.ExecutionMode != seam.ExecutionModeNativeAgent {
		return candidate, nativeCatalogUnavailable("actual_binding_missing", "The completed native receipt has no qualified actual binding.")
	}
	binding := *receipt.ActualBinding
	if !sameNativeCatalogBinding(binding, snapshot.Binding) || !nativeCatalogSourceMatches(receipt, snapshot) {
		return candidate, nativeCatalogStale("selection_changed", "The selected native route or model changed; prepare a fresh native catalog refresh.")
	}
	candidate = nativeCatalogCandidate{conversation: coordinate, attachment: attachment, sourceReceipt: seam.OpaqueID(receiptID), sourceSession: receipt.ProviderSession.ProviderSessionID}
	candidate.fingerprint, err = nativeCatalogFingerprint(query, snapshot, candidate.sourceReceipt, candidate.sourceSession)
	return candidate, err
}
