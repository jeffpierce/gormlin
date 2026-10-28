package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func qualifyNativeCatalogTx(ctx context.Context, query seam.NativeCatalogQuery, snapshot seam.NativeCatalogSnapshot) (nativeCatalogCandidate, error) {
	var candidate nativeCatalogCandidate
	if query.ExpectedHeadID == "" || query.ExpectedGeneration < 0 ||
		!nativeCatalogSelectionValid(query, snapshot) || snapshot.Tools.Count < 0 {
		return candidate, nativeCatalogUnavailable("snapshot_invalid", "The native tool catalog snapshot is unavailable.")
	}
	if err := snapshot.NativeHome.Validate(); err != nil {
		return candidate, nativeCatalogUnavailable("native_home_invalid", "The native host home is unavailable.")
	}
	attachment, err := validateAttachmentTx(ctx, query.AttachmentCoordinate.AttachmentID)
	if err != nil {
		return candidate, err
	}
	coordinate, err := coordinateTx(ctx, query.ConversationID)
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
	// A refresh re-imports the head's native session under the new tool
	// catalog; a head with no native session has nothing to refresh, and the
	// send would be refused at the continuation decision.
	native, found, err := completedHeadReceiptAt(ctx, string(query.ConversationID), string(query.ExpectedHeadID))
	if err != nil {
		return candidate, err
	}
	if !found {
		return candidate, nativeCatalogUnavailable("head_native_session_missing", "The conversation's last turn left no native session to refresh.")
	}
	candidate = nativeCatalogCandidate{conversation: coordinate, attachment: attachment,
		sourceReceipt: seam.OpaqueID(native.ReceiptID), sourceSession: native.Session.ProviderSessionID}
	candidate.fingerprint, err = nativeCatalogFingerprint(query, snapshot, candidate.sourceReceipt, candidate.sourceSession)
	return candidate, err
}
