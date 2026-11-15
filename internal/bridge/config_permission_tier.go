package bridge

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Resolve the agent from the conversation store, never from a page-supplied id.
func composerPermissionTier(ctx context.Context, deps Deps, view seam.ConfigView, conversation seam.OpaqueID) (seam.ResolvedPermissionTier, error) {
	var agent seam.OpaqueID
	if conversation != "" {
		if deps.Store == nil {
			return seam.ResolvedPermissionTier{}, fmt.Errorf("conversation identity reader unavailable")
		}
		transcript, err := deps.Store.LoadTranscript(ctx, conversation)
		if err != nil {
			return seam.ResolvedPermissionTier{}, err
		}
		if transcript.Conversation.ConversationID != conversation || transcript.Conversation.StandingAgentID == "" {
			return seam.ResolvedPermissionTier{}, fmt.Errorf("conversation standing agent identity unavailable")
		}
		agent = transcript.Conversation.StandingAgentID
	}
	return seam.ResolveConfiguredPermissionTier(view.General, conversation, agent, seam.ConfigRevisionInt(int64(view.Revision)))
}
