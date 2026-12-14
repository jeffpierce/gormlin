package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Rebuild an unprojected terminal answer from its durable admission and result,
// never the newest turn of the conversation or a former process's frame numbers.
func (s *Store) enqueueDurableDiscordOrigin(ctx context.Context, endpoint seam.SurfaceEndpoint, source discordSource) ([]seam.DiscordDelivery, error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return nil, err
	}
	// The message may have moved to a rollover successor before a turn took
	// it; the turn that answers it is then admitted there.
	var results []TerminalResultLine
	var admissions map[string]AdmissionLine
	operation, matched := "", 0
	for _, conversation := range s.rolloverChain(ctx, source.conversation) {
		if results, _, admissions, err = files.TerminalResults(ctx, string(conversation)); err != nil {
			return nil, err
		}
		if operation, matched, err = discordOriginAdmission(admissions, source.item); err != nil {
			return nil, err
		}
		if operation != "" {
			if conversation != source.conversation {
				s.log.Info("conversation.discord.origin_followed_rollover", "module", "conversation", "item_id", source.item,
					"from_conversation_id", source.conversation, "to_conversation_id", conversation, "operation_id", operation,
					"cause", "message_moved_to_rollover_successor", "effect", "the reply is read from the successor that answered it")
				source.conversation = conversation
			}
			break
		}
	}
	if matched > 1 {
		s.log.Info("conversation.discord.origin_replayed", "module", "conversation", "item_id", source.item, "admissions", matched,
			"operation_id", operation, "cause", "item_delivered_again_after_restart", "effect", "the newest turn answers the Discord message")
	}
	if operation == "" {
		s.noteDiscordOriginUnobserved(source)
		return nil, nil
	}
	var terminal *TerminalResultLine
	for i := range results {
		if results[i].OperationID == operation {
			terminal = &results[i]
		}
	}
	if terminal == nil && !admittedByThisProcess(operation) {
		// An earlier process was cut off during this turn: its answer is the
		// interrupted result (interrupted_result.go).
		admission := admissions[operation]
		payload, err := interruptedResultPayload(string(source.conversation), admission, interruptedStop{})
		if err != nil {
			return nil, fmt.Errorf("Discord origin interrupted result: %w", err)
		}
		terminal = &TerminalResultLine{EntryID: digestID(admission.EntryID + "\x00interrupted"), OperationID: operation, Result: payload, At: admission.At}
		s.log.Info("conversation.discord.origin_interrupted", "module", "conversation", "item_id", source.item, "operation_id", operation,
			"cause", "admission_without_result", "effect", "the reply says the turn was interrupted")
	}
	if terminal == nil {
		s.noteDiscordOriginUnobserved(source)
		return nil, nil
	}
	st := discordState
	st.mu.Lock()
	var previous seam.DiscordDelivery
	complete := false
	for _, rec := range st.deliveries {
		d := rec.delivery
		if d.ConversationID != source.conversation || string(d.OperationID) != operation || d.Destination != source.destination {
			continue
		}
		if d.Status == "delivered" && rec.final {
			complete = true
		}
		if d.Status == "delivered" && d.ProjectionRev > previous.ProjectionRev {
			previous = d
		}
	}
	st.mu.Unlock()
	if complete {
		return nil, nil
	}
	var result seam.Result
	if err := json.Unmarshal(terminal.Result, &result); err != nil {
		return nil, fmt.Errorf("Discord origin terminal result unreadable: %w", err)
	}
	attachment, err := openAttachment(ctx, endpoint, source.conversation)
	if err != nil {
		return nil, err
	}
	p := discordProjection{OperationID: seam.OpaqueID(operation), AttachmentID: attachment.AttachmentID, Finished: true, Revision: previous.ProjectionRev, RemoteIDs: append([]string{}, previous.RemoteMessageIDs...), Frame: seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: source.conversation, FrameID: seam.OpaqueID(terminal.EntryID)}, OperationID: seam.OpaqueID(operation)}}
	p.Content, p.Attachments, err = discordTerminalContent(result, source.conversation)
	if err != nil {
		return nil, err
	}
	d, err := createDiscordDelivery(endpoint, source.destination, source.conversation, p, 0)
	if err != nil {
		return nil, err
	}
	s.log.Info("conversation.discord.origin_output_restored", "module", "conversation", "item_id", source.item, "operation_id", operation, "delivery_id", d.DeliveryID, "effect", "original terminal reply queued from durable admission and result")
	return []seam.DiscordDelivery{d}, nil
}

// discordOriginAdmission is the operation whose admission names item and how
// many do. A crash between a delivery and its settle line replays the item, so
// one item can have admitted two turns (docs/manual/chat.md); the newest one
// answers it.
func discordOriginAdmission(admissions map[string]AdmissionLine, item seam.OpaqueID) (string, int, error) {
	operation, matched := "", 0
	for id, admission := range admissions {
		var accepted seam.Accepted
		if err := json.Unmarshal(admission.Accepted, &accepted); err != nil {
			return "", 0, fmt.Errorf("Discord origin admission unreadable: %w", err)
		}
		match := accepted.CommandID == item
		for _, inbox := range accepted.InboxItems {
			match = match || inbox.ItemID == item
		}
		if match {
			matched++
			if operation == "" || newerAdmission(admission, admissions[operation]) {
				operation = id
			}
		}
	}
	return operation, matched, nil
}

// newerAdmission orders two admissions of one conversation: the later time,
// then the later generation and entry.
func newerAdmission(a, b AdmissionLine) bool {
	if !a.At.Equal(b.At) {
		return a.At.After(b.At)
	}
	if a.Generation != b.Generation {
		return a.Generation > b.Generation
	}
	return a.EntryID > b.EntryID
}

// Missing/unknown terminal metadata is not permission to send a completed reply.
// Supported media uses the same artifact renderer as ordinary Discord delivery.
func discordTerminalContent(result seam.Result, conversation seam.OpaqueID) (string, []seam.DiscordRenderAttachment, error) {
	if result.ConversationID != "" && result.ConversationID != conversation {
		return "", nil, fmt.Errorf("Discord terminal result conversation mismatch")
	}
	switch result.Outcome {
	case seam.OutcomeCompleted:
		if result.Response == nil {
			return "", nil, fmt.Errorf("Discord completed result has no canonical response")
		}
	case seam.OutcomeFailed, seam.OutcomeCancelled, seam.OutcomeHeld, seam.OutcomeInterrupted:
		if result.Error == nil {
			return "", nil, fmt.Errorf("Discord noncompleted result lacks its required cause")
		}
	default:
		return "", nil, fmt.Errorf("Discord result has unknown terminal outcome")
	}
	text := ""
	var attachments []seam.DiscordRenderAttachment
	if result.Response != nil {
		text, attachments = discordText(result.Response), discordAttachments(result.Response)
	}
	if result.Outcome != seam.OutcomeCompleted {
		text += "\n[The agent's message ended with outcome: " + string(result.Outcome) + ".]"
	}
	return text, attachments, nil
}
