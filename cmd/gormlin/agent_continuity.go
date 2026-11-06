package main

import "context"

func (w *windowStartup) initializeAgentRoutes(ctx context.Context) error {
	report, err := w.store.EnsureConfiguredAgentRoutes(ctx)
	if err != nil {
		return err
	}
	for _, route := range report.Initialized {
		w.log.Info("configured agent route initialized", "module", "conversation", "receipt", true,
			"standing_agent_id", route.Target.StandingAgentID, "conversation_id", route.Target.ConversationID,
			"standing_route_id", route.RouteID, "route_revision", route.Revision, "config_revision", report.ConfigRevision)
	}
	for _, missing := range report.Unaddressable {
		// An unreadable definition is the operator's to act on, but host presence
		// owns that warning (once per config revision, and it clears live when the
		// entry is removed), so boot route setup only records it.
		if missing.Reason == "no_canonical_root" || missing.Reason == "agent_disabled" || missing.DefinitionRefused {
			w.log.Info("configured agent route not initialized", "module", "agents", "receipt", true,
				"standing_agent_id", missing.StandingAgentID, "config_revision", report.ConfigRevision, "cause", missing.Reason)
			continue
		}
		w.log.Warn("configured agent route unavailable", "effect", "standing_agent_is_not_started_until_its_route_is_configured", "module", "agents", "receipt", true,
			"standing_agent_id", missing.StandingAgentID, "config_revision", report.ConfigRevision, "cause", missing.Reason)
	}
	for _, ambiguous := range report.Ambiguous {
		w.log.Warn("configured agent destination requires selection", "effect", "standing_agent_waits_for_the_operator_to_pick_a_conversation", "cause", "multiple_candidate_conversations", "module", "agents", "receipt", true,
			"standing_agent_id", ambiguous.StandingAgentID, "config_revision", report.ConfigRevision,
			"candidate_count", len(ambiguous.ConversationIDs), "conversation_ids", ambiguous.ConversationIDs)
	}
	return nil
}
