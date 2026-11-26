package conversation

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const agentMainMessageProducer = "agent.message_main"

const agentMainChanged = "agent_main_changed"

func (s *Store) SendMainMessage(ctx, lifetime context.Context, principal, sender, target seam.OpaqueID, text, urgency string) (seam.InboxItem, error) {
	var item seam.InboxItem
	revision, prepared, err := s.prepareCurrentAgentDefinition(ctx, target)
	if err != nil {
		return item, err
	}
	definition, err := s.verifyAgentDefinition(ctx, revision, target, prepared)
	if err != nil {
		return item, err
	}
	if definition != nil {
		if !definition.Enabled {
			return item, catalogError(seam.CodeAgentDisabled, "agent_disabled", "The target standing agent is disabled.")
		}
		if !definition.Standing && target != seam.StandingAgentID {
			return item, catalogError(seam.CodeAgentUnavailable, "agent_not_standing", "The target is not a standing agent.")
		}
	}
	route, err := s.ReadAgentRoute(ctx, target)
	if err != nil {
		var failure seam.TypedError
		if errors.As(err, &failure) && failure.UnderlyingCause.Type == "agent_route_missing" {
			failure.Message = "This agent has no Main. Select one of its conversations in Chat and choose Make Main, or create one in Admin → Standing agents."
			return item, failure
		}
		return item, err
	}
	if route.Target.StandingAgentID != target {
		return item, catalogError(seam.CodeAgentUnavailable, "agent_route_owner_mismatch", "The saved Main belongs to a different agent.")
	}
	senderDefinition, err := s.verifyAgentDefinition(ctx, revision, sender, nil)
	if err != nil {
		return item, err
	}
	if sender != seam.StandingAgentID && (senderDefinition == nil || !senderDefinition.Standing) {
		return item, catalogError(seam.CodeAgentUnavailable, "sender_not_standing", "Only standing agents can send Main messages.")
	}
	name := string(sender)
	if senderDefinition != nil && senderDefinition.DisplayName != "" {
		name = senderDefinition.DisplayName
	} else if sender == seam.StandingAgentID {
		name = "Prime"
	}
	meta := &seam.InboxAgentMessage{SenderID: sender, SenderName: name, TargetID: target, Urgency: urgency}
	// Serialize with archive and context rollover while the common wake path
	// persists the destination's queue record and publishes the runnable item.
	ctx, flush := stateNotificationScope(ctx)
	defer flush()
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(route.Target.ConversationID))
	if err != nil {
		return item, err
	}
	defer lease.Release()
	commandID := seam.NewOpaqueID()
	identity := seam.WorkProducerIdentity{Kind: agentMainMessageProducer, ResourceID: commandID,
		PrincipalID: principal, StandingAgentID: target, ConversationID: route.Target.ConversationID}
	producer, err := s.NewWorkProducer(lifetime, identity, func(_ context.Context, _ seam.WorkProducerIdentity, _ int64) error {
		return checkAgentMain(meta.TargetID, route.Target.ConversationID)
	})
	if err != nil {
		return item, err
	}
	wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: commandID, ProducerRevision: 1,
		Source: route.Target, Destination: route.Target, ExpectedConfigRevision: revision, Input: seam.TextContent(text),
		InboxOrigin: seam.InboxOriginAgent, InboxSourceRef: "standing agent " + string(sender), InboxAgentMessage: meta})
	if err != nil {
		return item, err
	}
	return seam.InboxItem{ItemID: wake.WorkOriginID, ConversationID: wake.Destination.ConversationID,
		CreatedAt: wake.CreatedAt, AgentMessage: meta}, nil
}

func checkAgentMain(agent, conversation seam.OpaqueID) error {
	route, err := hub.route(string(agent))
	if err != nil && !errors.Is(err, errNotFound) {
		return catalogError(seam.CodeAgentUnavailable, "agent_route_read_failed", "The current Main route could not be verified.")
	}
	if err != nil || route.conversation != conversation {
		return catalogError(seam.CodeAgentUnavailable, agentMainChanged, "The target agent's Main changed before the message could be delivered.")
	}
	return nil
}

func (s *Store) persistAgentMainMessage(ctx context.Context, record *inboxRecord) error {
	files, err := settledFiles(s.transcriptFiles)
	if err == nil {
		err = appendInboxQueuedContext(ctx, files, record.item)
	}
	if err != nil {
		s.log.Warn("conversation.inbox.agent_message_write_failed", "module", "conversation", "conversation_id", record.item.ConversationID,
			"sender_id", record.item.AgentMessage.SenderID, "target_id", record.item.AgentMessage.TargetID,
			"item_id", record.item.ItemID, "cause", "agent_message_queue_write_failed")
		return catalogError(seam.CodeRouteUnavailable, "agent_message_queue_write_failed", "The message could not be saved to the target Main's inbox.")
	}
	record.durable = true
	return nil
}

func withoutAgentMainMessages(items []seam.InboxItem) []seam.InboxItem {
	retained := items[:0]
	for _, item := range items {
		if item.AgentMessage == nil {
			retained = append(retained, item)
		}
	}
	return retained
}

func (s *Store) logAgentMainDelivery(item seam.InboxItem, batchSize int) {
	meta := item.AgentMessage
	audit := s.log.With("module", "conversation", "receipt", true, "sender_id", meta.SenderID, "target_id", meta.TargetID,
		"conversation_id", item.ConversationID, "item_id", item.ItemID, "operation_id", item.OperationID, "batch_size", batchSize)
	switch item.State {
	case seam.InboxStateDelivered:
		audit.Info("conversation.inbox.agent_message_delivered")
	case seam.InboxStateFailed, seam.InboxStateCancelled:
		audit.Warn("conversation.inbox.agent_message_refused", "cause", item.Cause)
	}
}
