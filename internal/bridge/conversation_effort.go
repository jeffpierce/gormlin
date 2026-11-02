package bridge

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func resolveChoiceEffort(ctx context.Context, deps Deps, choice *seam.ConversationModelChoice) error {
	if choice == nil || deps.Config == nil {
		return fmt.Errorf("conversation effort resolution is unavailable")
	}
	reader, ok := deps.ConversationPreferences.(seam.ConversationAgentEffortReader)
	if !ok {
		return fmt.Errorf("conversation coordinate reader is unavailable")
	}
	agentEffort, agentThinkingLevel, err := reader.ConversationAgentEffort(ctx, *deps.Endpoint, choice.ConversationID)
	if err != nil {
		return err
	}
	view, err := deps.Config.ReadConfig(ctx)
	if err != nil {
		return err
	}
	resolved := seam.ResolveEffort(choice.EffortOverride, agentEffort, agentThinkingLevel, view.General.ThinkingLevel)
	choice.Effort, choice.EffortSource = resolved.Value, seam.ConversationEffortSource(resolved.Source)
	inherited := seam.ResolveEffort("", agentEffort, agentThinkingLevel, view.General.ThinkingLevel)
	choice.InheritedEffort, choice.InheritedEffortSource = inherited.Value, seam.ConversationEffortSource(inherited.Source)
	return nil
}

func readEffectiveConversationChoice(ctx context.Context, deps Deps, store seam.ConversationModelChoiceStore,
	conversationID seam.OpaqueID, log *slog.Logger) (seam.ConversationModelChoice, error) {
	var preference *seam.RouteModelIntent
	if deps.ConversationPreferences != nil {
		var err error
		preference, err = deps.ConversationPreferences.ConversationAgentPreference(ctx, *deps.Endpoint, conversationID)
		if err != nil {
			log.Warn("agent model preference unavailable", "module", "bridge", "conversation_id", conversationID,
				"cause_type", "agent_preference_unavailable", "error", err.Error())
			preference = nil
		}
	}
	choice, err := store.ReadConversationModelChoice(ctx, *deps.Endpoint, conversationID, preference)
	if err != nil {
		return choice, err
	}
	if err := resolveChoiceEffort(ctx, deps, &choice); err != nil {
		return choice, err
	}
	return choice, nil
}
