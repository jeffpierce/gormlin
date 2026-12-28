package conversation

import (
	"context"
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
	state              string
	operationID        seam.OpaqueID
}

type liveRefresh = nativeCatalogStoredRefresh

func (s *Store) consumeNativeCatalogRefresh(cmd seam.SendCommand, accepted seam.Accepted) {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" || accepted.NativeCatalogRefresh == nil {
		return
	}
	ref := *accepted.NativeCatalogRefresh
	pending := finishNativeCatalogRefresh(ref.CommandID, "consumed", accepted.OperationID)
	s.log.Info("conversation.native_catalog.refresh_consumed", "module", "conversation", "command_id", ref.CommandID,
		"operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "was_pending", pending, "at", time.Now().UTC())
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

// loadNativeCatalogRefreshByCommand returns errNotFound when none exists.
func loadNativeCatalogRefreshByCommand(_ context.Context, commandID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for _, r := range live.refreshes {
		if r.ref.CommandID == commandID {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, errNotFound
}

// loadNativeCatalogRefreshByConversation returns the newest pending refresh.
func loadNativeCatalogRefreshByConversation(_ context.Context, conversationID seam.OpaqueID) (nativeCatalogStoredRefresh, error) {
	live.mu.Lock()
	defer live.mu.Unlock()
	for i := len(live.refreshes) - 1; i >= 0; i-- {
		if r := live.refreshes[i]; r.conversationID == conversationID && r.state == "pending" {
			return *r, nil
		}
	}
	return nativeCatalogStoredRefresh{}, errNotFound
}
