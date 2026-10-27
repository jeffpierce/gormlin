package conversation

import (
	"context"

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

// LoadNativeCatalogAction once replayed a saved action by command identity.
// Command replay is gone, so no saved action ever exists.
func (s *Store) LoadNativeCatalogAction(_ context.Context, _ seam.NativeCatalogCommand) (*seam.ConversationMutation, error) {
	return nil, nil
}

func (s *Store) prepareNativeCatalogTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.NativeCatalogCommand, snapshot seam.NativeCatalogSnapshot, result *seam.ConversationMutation) error {
	candidate, err := qualifyNativeCatalogTx(ctx, nil, cmd.NativeCatalogQuery, snapshot)
	if err != nil {
		return err
	}
	if cmd.ExpectedFingerprint == "" || cmd.ExpectedFingerprint != candidate.fingerprint {
		return nativeCatalogStale("fingerprint_changed", "The native catalog changed; inspect it again before preparing refresh.")
	}
	ref := seam.NativeCatalogRefreshRef{CommandID: cmd.CommandID, ReceiptID: result.ReceiptID, SourceReceiptID: candidate.sourceReceipt,
		SourceSessionID: candidate.sourceSession, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Snapshot: snapshot}
	live.mu.Lock()
	superseded := 0
	for _, r := range live.refreshes {
		if r.conversationID == cmd.ConversationID && r.state == "pending" {
			r.state = "superseded"
			superseded++
		}
	}
	live.refreshes = append(live.refreshes, &liveRefresh{ref: ref, conversationID: cmd.ConversationID, attachmentID: cmd.AttachmentID,
		attachmentRev: cmd.AttachmentRevision, endpoint: cmd.Endpoint, expectedHeadID: cmd.ExpectedHeadID,
		expectedGeneration: cmd.ExpectedGeneration, fingerprint: candidate.fingerprint, state: "pending"})
	live.mu.Unlock()
	s.log.Info("conversation.native_catalog.refresh_prepared", "module", "conversation", "command_id", cmd.CommandID,
		"conversation_id", cmd.ConversationID, "head_id", cmd.ExpectedHeadID, "generation", cmd.ExpectedGeneration, "superseded", superseded)
	providerEffect := false
	result.ProviderEffect = &providerEffect
	result.Conversation, result.Attachment = candidate.conversation, &candidate.attachment
	result.NativeRefresh = &seam.NativeCatalogRefreshState{NativeCatalogRefreshRef: ref, State: "pending"}
	return nil
}

func (s *Store) cancelNativeCatalogTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.NativeCatalogCommand, result *seam.ConversationMutation) error {
	if cmd.RefreshCommandID == "" {
		return nativeCatalogStale("refresh_command_missing", "The pending native catalog refresh command is required.")
	}
	stored, err := loadNativeCatalogRefreshByCommandTx(ctx, nil, cmd.RefreshCommandID)
	if err != nil {
		return nativeCatalogStale("refresh_missing", "The pending native catalog refresh no longer exists.")
	}
	if stored.state != "pending" {
		return nativeCatalogStale("refresh_not_pending", "The pending native catalog refresh is no longer pending.")
	}
	if stored.conversationID != cmd.ConversationID {
		return nativeCatalogStale("refresh_conversation", "The pending native catalog refresh belongs to another conversation.")
	}
	attachment, err := validateAttachmentTx(ctx, nil, cmd.AttachmentCoordinate)
	if err != nil {
		return err
	}
	if err := validateNativeCatalogRefreshPrincipalTx(ctx, nil, stored, cmd.Endpoint); err != nil {
		return err
	}
	if !finishNativeCatalogRefresh(cmd.RefreshCommandID, "cancelled", "") {
		return nativeCatalogStale("refresh_race", "The pending native catalog refresh changed before cancellation.")
	}
	conversation, err := coordinateTx(ctx, nil, cmd.ConversationID)
	if err != nil {
		return err
	}
	s.log.Info("conversation.native_catalog.refresh_cancelled", "module", "conversation", "command_id", cmd.RefreshCommandID, "conversation_id", cmd.ConversationID)
	result.Conversation, result.Attachment = conversation, &attachment
	result.NativeRefresh = &seam.NativeCatalogRefreshState{NativeCatalogRefreshRef: stored.ref, State: "cancelled"}
	providerEffect := false
	result.ProviderEffect = &providerEffect
	return nil
}
