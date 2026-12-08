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
	terminal, _, indexErr := readDeliveryIndex(ctx, files, string(source.conversation), "discord_origin", transcriptIndexStrict, indexedDiscordTerminal(source.item))
	if deliveryIndexUnwired(indexErr) {
		terminal, indexErr = legacyDiscordTerminal(ctx, files, source)
	}
	if indexErr != nil {
		return nil, indexErr
	}
	if terminal == nil {
		s.noteDiscordOriginUnobserved(source)
		return nil, nil
	}
	operation := terminal.OperationID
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

func legacyDiscordTerminal(ctx context.Context, files *TranscriptFiles, source discordSource) (*TerminalResultLine, error) {
	results, _, admissions, err := files.TerminalResults(ctx, string(source.conversation))
	if err != nil {
		return nil, err
	}
	operation := ""
	for id, admission := range admissions {
		var accepted seam.Accepted
		if err := json.Unmarshal(admission.Accepted, &accepted); err != nil {
			return nil, fmt.Errorf("Discord origin admission unreadable: %w", err)
		}
		match := accepted.CommandID == source.item
		for _, item := range accepted.InboxItems {
			match = match || item.ItemID == source.item
		}
		if match {
			if operation != "" && operation != id {
				return nil, fmt.Errorf("Discord origin has multiple admitted operations")
			}
			operation = id
		}
	}
	if operation == "" {
		return nil, nil
	}
	var terminal *TerminalResultLine
	for i := range results {
		if results[i].OperationID == operation {
			terminal = &results[i]
		}
	}
	return terminal, nil

}

func indexedDiscordTerminal(item seam.OpaqueID) func(*deliveryIndexRead) (*TerminalResultLine, error) {
	return func(r *deliveryIndexRead) (*TerminalResultLine, error) {
		root, err := readInboxPage[inboxIndexRoot](r, "")
		if err != nil {
			return nil, err
		}
		if err := inboxRefusal(root.Committed); err != nil {
			return nil, err
		}
		if err := inboxRefusal(root.Admission); err != nil {
			return nil, err
		}
		command, err := readInboxPage[[]inboxIndexRef](r, inboxIndexKey("command", item))
		if err != nil {
			return nil, err
		}
		meta, err := readInboxPage[inboxIndexItem](r, inboxIndexKey("item", item))
		if err != nil {
			return nil, err
		}
		var operation string
		visited := make(map[string]bool)
		for _, ref := range append(command, meta.Refs...) {
			if ref.Kind != "admission" || visited[ref.Entry] {
				continue
			}
			visited[ref.Entry] = true
			r.receipt.SelectedEntries++
			// TerminalResults historically selects the latest admission per
			// operation. An older match cannot override a newer admission.
			var latest transcriptIndexLocator
			err := r.iterate(transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: string(ref.Operation), NewestFirst: true}, func(loc transcriptIndexLocator) (bool, error) {
				if loc.Kind == "admission" {
					latest = loc
					return false, nil
				}
				return true, nil
			})
			if err != nil {
				return nil, err
			}
			if latest.EntryID == "" {
				return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			if latest.EntryID != ref.Entry {
				continue
			}
			admission, err := r.readLine(latest)
			if err != nil {
				return nil, err
			}
			var a seam.Accepted
			if err := json.Unmarshal(admission.Accepted, &a); err != nil {
				return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
			}
			match := a.CommandID == item
			for _, candidate := range a.InboxItems {
				match = match || candidate.ItemID == item
			}
			if !match {
				return nil, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable}
			}
			if operation != "" && operation != admission.OperationID {
				return nil, fmt.Errorf("Discord origin has multiple admitted operations")
			}
			operation = admission.OperationID
		}
		if operation == "" {
			return nil, nil
		}
		var terminal *TerminalResultLine
		err = r.iterate(transcriptIndexQuery{Posting: transcriptIndexByOperation, Key: operation, NewestFirst: true}, func(loc transcriptIndexLocator) (bool, error) {
			if loc.Kind != "result" {
				return true, nil
			}
			result, err := r.readLine(loc)
			if err != nil {
				return false, err
			}
			terminal = &TerminalResultLine{EntryID: result.EntryID, OperationID: operation, Result: result.Result, At: result.At}
			return false, nil
		})
		return terminal, err
	}
}
