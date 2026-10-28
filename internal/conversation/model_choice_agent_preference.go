package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type resolvingModelPreferenceKey struct{}

func (s *Store) readAgentModelPreference(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID) *seam.RouteModelIntent {
	if s == nil || s.modelAgentPreferenceReader == nil || ctx.Value(resolvingModelPreferenceKey{}) != nil {
		return nil
	}
	lookup := context.WithValue(ctx, resolvingModelPreferenceKey{}, true)
	preference, err := s.modelAgentPreferenceReader.ConversationAgentPreference(lookup, endpoint, conversationID)
	if err != nil {
		s.log.Warn("conversation.model_choice.agent_preference_unavailable", "module", "conversation", "conversation_id", conversationID, "cause_type", "preference_read_failed", "error", err.Error())
		return nil
	}
	return preference
}
