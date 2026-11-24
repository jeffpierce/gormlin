package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r conversationModelPreferences) ConversationEffortDefaults(ctx context.Context, _ seam.SurfaceEndpoint, id seam.OpaqueID) (string, string, string, error) {
	if r.config == nil || r.store == nil {
		return "", "", "", fmt.Errorf("conversation_effort_owner_unavailable")
	}
	coordinate, err := r.store.ReadConversationCoordinate(ctx, id)
	if err != nil {
		return "", "", "", err
	}
	return r.config.ConversationEffortDefaults(ctx, coordinate.StandingAgentID)
}
