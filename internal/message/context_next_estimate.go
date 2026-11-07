package message

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
)

var _ seam.UsageContextEstimator = (*Authority)(nil)

// EstimateNextRequest is Gormlin's local estimate of the next request this
// conversation would send when no provider has counted one: the standing
// agent's instructions, the host tool catalog its role admits (as advertised,
// after deferral) and the transcript. A new empty conversation is its
// instructions plus tools plus the host blocks a turn adds (keyframe, Palace
// context and bootstrap, skills index, permission tier). It makes no provider call and admits nothing; the
// Chat meter shows it as an estimate.
func (a *Authority) EstimateNextRequest(ctx context.Context, conversationID seam.OpaqueID) (seam.ContextRequestEstimate, error) {
	coordinates, ok := a.store.(seam.ConversationCoordinateReader)
	if !ok {
		return seam.ContextRequestEstimate{}, errors.New("conversation coordinates unavailable")
	}
	conversation, err := coordinates.ReadConversationCoordinate(ctx, conversationID)
	if err != nil {
		return seam.ContextRequestEstimate{}, fmt.Errorf("read conversation: %w", err)
	}
	revision, err := a.acceptanceRevision(ctx)
	if err != nil {
		return seam.ContextRequestEstimate{}, fmt.Errorf("read configuration revision: %w", err)
	}
	cmd := seam.SendCommand{ConversationID: conversationID, StandingAgentID: conversation.StandingAgentID}
	definition, typed := a.resolveStandingAgent(ctx, revision, &cmd)
	if typed != nil {
		return seam.ContextRequestEstimate{}, fmt.Errorf("resolve standing agent: %s", typed.UnderlyingCause.Type)
	}
	_, defs, roleErr := a.admitRole(conversation.StandingAgentID, definition)
	if roleErr != nil {
		return seam.ContextRequestEstimate{}, fmt.Errorf("admit role tools: %s", roleErr.UnderlyingCause.Type)
	}
	if set := toolload.New(defs); set != nil {
		control := &seam.HostToolControl{Definitions: defs, Deferral: set.Deferral()}
		defs, _ = control.Advertised(false)
	}
	transcript, err := a.store.LoadTranscript(ctx, conversationID)
	if err != nil {
		return seam.ContextRequestEstimate{}, fmt.Errorf("load transcript: %w", err)
	}
	tools := seam.EstimateToolDefinitionTokens(defs)
	req := seam.DispatchRequest{AgentDefinition: definition, History: transcript}
	a.nextRequestHostBlocks(ctx, revision, cmd, definition, transcript, &req)
	body := contextplan.Estimate(req)
	a.logWith("", "").Debug("message: next-request estimate parts", "decision_point", "next_request_estimate", "conversation_id", conversationID,
		"body_tokens", body, "tool_tokens", tools, "history_entries", len(transcript.Entries), "instructions_bytes", instructionBytes(definition),
		"keyframe_bytes", len(req.Keyframe), "skills_index_bytes", len(req.SkillsIndex))
	return seam.ContextRequestEstimate{InputTokens: body + tools, ToolTokens: tools, HistoryEntries: len(transcript.Entries)}, nil
}

func instructionBytes(definition *seam.StandingAgentDefinition) int {
	if definition == nil {
		return 0
	}
	return len(provider.ComposeStandingAgentInstructions(definition.EffectiveInstructions()))
}
