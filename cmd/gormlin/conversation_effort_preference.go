package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r conversationModelPreferences) ConversationAgentEffort(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (string, string, error) {
	if r.config == nil || r.store == nil {
		return "", "", fmt.Errorf("agent_effort_owner_unavailable")
	}
	coordinate, err := r.store.ReadConversationCoordinate(ctx, id)
	if err != nil {
		return "", "", err
	}
	snapshot, err := r.config.Read(ctx)
	if err != nil {
		return "", "", err
	}
	definition, err := r.config.ResolveStandingAgent(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), coordinate.StandingAgentID)
	if err != nil {
		return "", "", err
	}
	if definition == nil {
		return "", "", nil
	}
	effort, thinkingLevel := "", ""
	if definition.Effort != nil {
		effort = *definition.Effort
	}
	if definition.ThinkingLevel != nil {
		thinkingLevel = *definition.ThinkingLevel
	}
	return effort, thinkingLevel, nil
}
