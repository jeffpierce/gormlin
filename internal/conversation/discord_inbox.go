package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SubmitDiscordInbox admits one host-verified Discord event into the normal
// operator inbox. A redelivery of the same event remains bound to its original
// conversation after tab changes.
func (s *Store) SubmitDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission) (seam.DiscordInboxReceipt, error) {
	return s.submitDiscordInbox(ctx, admission, seam.NewOpaqueID)
}

func (s *Store) submitDiscordInbox(ctx context.Context, admission seam.DiscordInboxAdmission, newID func() seam.OpaqueID) (seam.DiscordInboxReceipt, error) {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	var out seam.DiscordInboxReceipt
	if err := validateDiscordAdmission(admission); err != nil {
		return out, err
	}
	// Copy nested input and route values so the caller's slices are not shared.
	raw, err := json.Marshal(admission)
	if err != nil {
		return out, err
	}
	var frozen seam.DiscordInboxAdmission
	if err = json.Unmarshal(raw, &frozen); err != nil {
		return out, err
	}
	frozen.Endpoint = admission.Endpoint
	admission = frozen
	st := discordState
	sourceKey := [2]string{string(admission.Source.IntegrationID), admission.Source.EventID}
	st.mu.Lock()
	old, seen := st.sources[sourceKey]
	st.mu.Unlock()
	var lost *discordSource
	if seen {
		if old.attempt != nil {
			return s.finishDiscordInbox(ctx, admission, sourceKey, old.attempt)
		}
		if old.pendingItem == nil && !old.rebuilt {
			return out, admissionConflict("discord_admission_pending", "This Discord event is still being admitted. Retry after it finishes.")
		}
		// An earlier run's event is looked for only once the inbox queue log is
		// back in memory: until then an edit or a rollover move of its message
		// is only in the log, and readmitting the event would replace it.
		if err := s.awaitDiscordRestore(ctx, admission, old); err != nil {
			return out, err
		}
		receipt, found, dupErr := s.readDiscordDuplicate(ctx, admission.Endpoint, old)
		if dupErr != nil || found {
			return receipt, dupErr
		}
		// Nothing of the earlier admission is in the inbox or a committed
		// message. With its saved item it is admitted again under that item, in
		// the same conversation; without one it is admitted as a new event.
		if old.pendingItem != nil {
			lost = &old
		}
		s.log.Info("conversation.discord.event_readmitted", "module", "conversation", "event_id", admission.Source.EventID,
			"integration_id", admission.Source.IntegrationID, "lost_item_id", old.item, "conversation_id", old.conversation,
			"same_item", lost != nil, "cause", "earlier_item_not_found")
	}
	var target seam.ConversationCoordinate
	if lost != nil {
		target, err = readCoordinate(ctx, lost.conversation)
	} else {
		target, err = discordTarget(ctx, admission)
	}
	if err != nil {
		s.log.Warn("conversation.discord.route_refused", "effect", "the Discord event is not delivered to a conversation", "module", "conversation", "event_id", admission.Source.EventID,
			"routed_by", discordRouteReason(admission.Source.RouteIntent), "cause", err.Error())
		return out, err
	}
	attachment, err := openAttachment(ctx, admission.Endpoint, target.ConversationID)
	if err != nil {
		return out, err
	}
	// Reserve the identity before thread or event facts can be written. An
	// unresolved reservation remains held after an attempted event write.
	f := s.flight()
	var itemID seam.OpaqueID
	var reservation *inboxSubmissionAttempt
	f.mu.Lock()
	for attempt := 0; attempt < 32; attempt++ {
		var candidate seam.OpaqueID
		if lost != nil {
			candidate = lost.item
		} else {
			candidate = newID()
		}
		if candidate == "" || inboxIdentityTakenLocked(f, candidate) {
			if lost != nil {
				break
			}
			continue
		}
		itemID = candidate
		reservation = &inboxSubmissionAttempt{item: seam.InboxItem{ItemID: itemID, ConversationID: target.ConversationID}}
		if f.inboxSubmissions == nil {
			f.inboxSubmissions = make(map[seam.OpaqueID]*inboxSubmissionAttempt)
		}
		f.inboxSubmissions[itemID] = reservation
		break
	}
	f.mu.Unlock()
	if reservation == nil {
		return out, inboxIdentityConflict()
	}
	source := discordSource{bot: admission.Source.BotID, operator: admission.Source.OperatorID,
		channel: admission.Source.DMChannelID, item: itemID, conversation: target.ConversationID,
		destination: seam.DiscordDestination{IntegrationID: admission.Source.IntegrationID, BotID: admission.Source.BotID, OperatorID: admission.Source.OperatorID, DMChannelID: admission.Source.DMChannelID, BindingRev: admission.Source.BindingRev, ConfigRev: admission.Source.ConfigRev}}
	if lost != nil {
		source.destination = lost.destination
	}
	st.mu.Lock()
	other, exists := st.sources[sourceKey]
	if !exists || (seen && other.item == old.item && other.attempt == nil) {
		st.sources[sourceKey] = source
		exists = false
	}
	st.mu.Unlock()
	if exists {
		f.mu.Lock()
		delete(f.inboxSubmissions, itemID)
		f.mu.Unlock()
		if other.attempt != nil {
			return s.finishDiscordInbox(ctx, admission, sourceKey, other.attempt)
		}
		if other.pendingItem == nil {
			return out, admissionConflict("discord_admission_pending", "This Discord event is still being admitted. Retry after it finishes.")
		}
		return s.readDiscordAdmitted(ctx, admission.Endpoint, other)
	}
	ready := false
	defer func() {
		if !ready {
			f.mu.Lock()
			if f.inboxSubmissions[itemID] == reservation {
				delete(f.inboxSubmissions, itemID)
			}
			f.mu.Unlock()
		}
		if !ready {
			st.mu.Lock()
			if current, ok := st.sources[sourceKey]; ok && current.item == itemID {
				if lost != nil {
					st.sources[sourceKey] = *lost
				} else {
					delete(st.sources, sourceKey)
				}
			}
			st.mu.Unlock()
		}
	}()
	if lost == nil && admission.Source.RouteIntent != nil && admission.Source.RouteIntent.RemoteThreadID != "" {
		if err = bindDiscordThreadContext(ctx, admission.Source, target, attachment); err != nil {
			return out, err
		}
	}
	coord := seam.AttachmentCoordinate{Endpoint: admission.Endpoint, AttachmentID: attachment.AttachmentID,
		AttachmentRevision: attachment.Revision, ConversationID: target.ConversationID}
	now := time.Now().UTC()
	command := seam.SendCommand{Envelope: seam.Envelope{SchemaVersion: seam.SchemaSendCommand},
		CommandID: itemID, StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID,
		ConversationHeadID: target.HeadID, ExpectedConversationGeneration: int(target.Generation),
		MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration,
		Input: admission.Content, Stream: true, Origin: &seam.AcceptedOrigin{AttachmentCoordinate: coord, Kind: "local-gui", Transport: "discord"}}
	// The event is recorded in the conversation's transcript before its item
	// is queued, so a failed write queues nothing.
	outputStart, err := discordFramesHead(ctx, target.ConversationID)
	if err != nil {
		return out, err
	}
	if lost != nil && lost.outputPinned {
		outputStart = lost.outputStart
	}
	f.mu.Lock()
	if f.inboxSubmissions[itemID] != reservation || f.inbox[itemID] != nil || f.rehomeAttempts[itemID] != nil || f.wakes[itemID] != nil || f.live[itemID] != nil {
		f.mu.Unlock()
		return out, inboxIdentityConflict()
	}
	sequence := f.nextInboxSequence()
	f.mu.Unlock()
	item := seam.InboxItem{ItemID: itemID, ConversationID: target.ConversationID, Origin: "operator", Transport: "discord",
		SourceRef: "Discord DM", Content: admission.Content, State: "pending", Revision: 1,
		ArrivalSequence: sequence, CreatedAt: now, Send: &command}
	if lost != nil {
		item = *lost.pendingItem
	}
	event := discordEventLine{IntegrationID: admission.Source.IntegrationID, EventID: admission.Source.EventID,
		BotID: admission.Source.BotID, OperatorID: admission.Source.OperatorID, DMChannelID: admission.Source.DMChannelID,
		ItemID: itemID, OutputStart: outputStart, Destination: &source.destination, PendingItem: &item,
		PendingSend: item.Send, PendingOrigin: discordItemOrigin(item), PendingEndpoint: discordItemEndpoint(item)}
	attempt := &discordInboxAttempt{target: target, attachment: attachment, item: item, event: event, reservation: reservation, eventDone: lost != nil}
	st.mu.Lock()
	source.outputStart, source.outputPinned = outputStart, true
	source.pendingItem = &item
	source.attempt = attempt
	st.sources[sourceKey] = source
	st.mu.Unlock()
	ready = true
	return s.finishDiscordInbox(ctx, admission, sourceKey, attempt)
}

func validateDiscordAdmission(a seam.DiscordInboxAdmission) error {
	s := a.Source
	if s.IntegrationID == "" || s.EventID == "" || s.BotID == "" || s.OperatorID == "" || s.DMChannelID == "" ||
		s.BindingRev < 1 || s.ConfigRev < 1 || len(s.EventID) > 128 || !inboxHasContent(a.Content) {
		return admissionProtocol("discord_event_invalid", "The Discord event is missing required host-verified identity or content.")
	}
	if len(a.Content.Blocks) > 64 {
		return admissionProtocol("discord_content_limit", "This Discord message has too many content blocks.")
	}
	return nil
}

// readDiscordAdmitted answers a redelivery that another admission of the same
// event already handled. It does not admit the event again, so an item that
// is no longer found (its conversation was archived) is returned as an error.
func (s *Store) readDiscordAdmitted(ctx context.Context, endpoint seam.SurfaceEndpoint, source discordSource) (seam.DiscordInboxReceipt, error) {
	receipt, found, err := s.readDiscordDuplicate(ctx, endpoint, source)
	if err == nil && !found {
		err = fmt.Errorf("conversation: the message of this Discord event (item %s) is no longer in conversation %s", source.item, source.conversation)
	}
	return receipt, err
}

// readDiscordDuplicate answers a redelivered event with the item its first
// delivery queued. A rollover moves a waiting message to the successor and
// the turn that takes it is admitted there, so the item is looked for along
// the rollover chain of the conversation the event was queued in: in the
// inbox, then (after a restart) in each conversation's committed messages.
// found is false when it is in neither.
func (s *Store) readDiscordDuplicate(ctx context.Context, endpoint seam.SurfaceEndpoint, source discordSource) (seam.DiscordInboxReceipt, bool, error) {
	var out seam.DiscordInboxReceipt
	chain := s.rolloverChain(ctx, source.conversation)
	item, ok := s.ReadInboxItem(source.item)
	if ok && (!slices.Contains(chain, item.ConversationID) || item.Transport != "discord" || item.Send == nil || item.Send.CommandID != source.item) {
		return out, false, inboxIdentityConflict()
	}
	holder := item.ConversationID
	for i := 0; !ok && source.rebuilt && s.transcriptFiles != nil && i < len(chain); i++ {
		// The item was committed by an earlier process; its message keeps it.
		var lookupErr error
		if item, ok, lookupErr = s.transcriptFiles.committedInboxItem(ctx, string(chain[i]), source.item); lookupErr != nil {
			return out, false, lookupErr
		}
		holder = chain[i]
	}
	if !ok {
		return out, false, nil
	}
	if holder != source.conversation {
		s.log.Info("conversation.discord.duplicate_followed_rollover", "module", "conversation", "item_id", source.item,
			"from_conversation_id", source.conversation, "to_conversation_id", holder,
			"cause", "message_moved_to_rollover_successor", "effect", "the redelivered event is answered with the item the successor holds")
	}
	target, err := readCoordinate(ctx, holder)
	if err != nil {
		return out, true, err
	}
	attachment, err := openAttachment(ctx, endpoint, target.ConversationID)
	if err != nil {
		return out, true, err
	}
	return seam.DiscordInboxReceipt{Item: item, Conversation: target, Attachment: attachment, Duplicate: true}, true, nil
}
