package conversation

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeCatalogStoredRefresh is one prepared native tool refresh. It lives in
// this process only; a restart drops every prepared refresh.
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

type liveRefresh = nativeCatalogStoredRefresh

func (s *Store) consumeNativeCatalogRefreshTx(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return nil
	}
	if accepted.NativeCatalogRefresh == nil {
		if _, err := loadNativeCatalogRefreshByConversationTx(ctx, cmd.ConversationID); err == nil {
			return nativeCatalogStale("refresh_reference_missing", "A prepared native catalog refresh must be explicitly attached to this send.")
		}
		return nil
	}
	ref := *accepted.NativeCatalogRefresh
	query := nativeCatalogQueryForCommand(cmd, ref.Snapshot)
	if _, err := qualifyNativeCatalogTx(ctx, query, ref.Snapshot); err != nil {
		return err
	}
	stored, err := loadNativeCatalogRefreshByCommandTx(ctx, ref.CommandID)
	if err != nil {
		return err
	}
	if stored.state != "pending" {
		return nativeCatalogStale("refresh_not_pending", "The prepared native catalog refresh is no longer pending.")
	}
	if !finishNativeCatalogRefresh(ref.CommandID, "consumed", accepted.OperationID) {
		return nativeCatalogStale("refresh_race", "The prepared native catalog refresh changed before dispatch.")
	}
	s.log.Info("conversation.native_catalog.refresh_consumed", "module", "conversation", "command_id", ref.CommandID,
		"operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "at", time.Now().UTC())
	return nil
}

// finishNativeCatalogRefresh moves a pending refresh to a terminal state.
func finishNativeCatalogRefresh(commandID seam.OpaqueID, state string, operationID seam.OpaqueID) bool {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, r := range live.refreshes {
		if r.ref.CommandID == commandID && r.state == "pending" {
			r.state, r.operationID = state, operationID
			return true
		}
	}
	return false
}

// loadNativeCatalogRefreshByCommandTx returns sql.ErrNoRows when none exists.
func loadNativeCatalogRefreshByCommandTx(_ context.Context, commandID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, r := range live.refreshes {
		if r.ref.CommandID == commandID {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, sql.ErrNoRows
}

// loadNativeCatalogRefreshByConversationTx returns the newest pending refresh.
func loadNativeCatalogRefreshByConversationTx(_ context.Context, conversationID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for i := len(live.refreshes) - 1; i >= 0; i-- {
		if r := live.refreshes[i]; r.conversationID == conversationID && r.state == "pending" {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, sql.ErrNoRows
}

