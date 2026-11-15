package conversation

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Accepted ingress owns only its accepted operation, not all future output in
// an old conversation. The durable event fact pins the original destination
// before scheduling; a current Main switch cannot redirect or hide that reply.
func (s *Store) enqueueDiscordOrigins(ctx context.Context, endpoint seam.SurfaceEndpoint, destination seam.DiscordDestination, limit int) ([]seam.DiscordDelivery, error) {
	st := discordState
	st.mu.Lock()
	sources := make([]discordSource, 0)
	for _, source := range st.sources {
		if source.outputPinned && sameDiscordOriginDestination(source.destination, destination) {
			sources = append(sources, source)
		}
	}
	st.mu.Unlock()
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].outputStart != sources[j].outputStart {
			return sources[i].outputStart < sources[j].outputStart
		}
		return sources[i].item < sources[j].item
	})
	seen := map[seam.OpaqueID]bool{}
	for _, source := range sources {
		destination := source.destination // retain original provenance; current config is observed by the send attempt
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		operation, start := discordOriginOperation(source)
		if operation == "" {
			if source.rebuilt {
				d, err := s.enqueueDurableDiscordOrigin(ctx, endpoint, source)
				if err != nil {
					s.logDiscordOriginFailure(source, err)
					continue
				}
				if len(d) > 0 {
					return d, nil
				}
			}
			continue
		}
		if seen[operation] {
			continue
		}
		seen[operation] = true
		st.mu.Lock()
		finished, through := false, start
		for _, rec := range st.deliveries {
			d := rec.delivery
			if d.ConversationID == source.conversation && d.OperationID == operation && d.Destination == destination && d.Status == "delivered" {
				if rec.final {
					finished = true
				}
				if d.ThroughSequence > through {
					through = d.ThroughSequence
				}
			}
		}
		st.mu.Unlock()
		if finished {
			continue
		}
		attachment, err := openAttachment(ctx, endpoint, source.conversation)
		if err != nil {
			s.logDiscordOriginFailure(source, err)
			continue
		}
		p, exists := readDiscordProjection(endpoint, destination, source.conversation, through)
		if !exists || p.OperationID != operation {
			p = discordProjection{OperationID: operation, ThroughSequence: through, AttachmentID: attachment.AttachmentID}
		}
		frames, err := readDiscordFrames(ctx, source.conversation, p.ThroughSequence, limit)
		if err != nil {
			s.logDiscordOriginFailure(source, err)
			continue
		}
		matching := make([]seam.ConversationFrame, 0, len(frames))
		scanned := p.ThroughSequence
		for _, f := range frames {
			scanned = f.ConversationSequence
			if f.OperationID == operation {
				matching = append(matching, f)
			}
		}
		projected := projectDiscordFrames(p, matching)
		projected.AttachmentID = attachment.AttachmentID
		if len(matching) == 0 {
			projected.ThroughSequence = scanned
		}
		if projected.Content == p.Content && !projected.Finished {
			saveDiscordProjection(endpoint, destination, source.conversation, projected)
			continue
		}
		d, err := createDiscordDelivery(endpoint, destination, source.conversation, projected, start)
		if err != nil {
			s.logDiscordOriginFailure(source, err)
			continue
		}
		s.log.Info("conversation.discord.origin_output_queued", "module", "conversation", "delivery_id", d.DeliveryID, "conversation_id", source.conversation, "item_id", source.item, "operation_id", operation)
		return []seam.DiscordDelivery{d}, nil
	}
	return nil, nil
}

func discordOriginOperation(source discordSource) (seam.OpaqueID, int64) {
	// After restart the durable command identity, not a prior process's frame
	// number, selects the operation. Never guess from the conversation's latest turn.
	for _, f := range journalFramesAfter(string(source.conversation), 0) {
		if f.SchemaVersion != seam.SchemaAccepted {
			continue
		}
		var accepted seam.Accepted
		if json.Unmarshal(f.Payload, &accepted) != nil {
			continue
		}
		matches := accepted.CommandID == source.item
		for _, item := range accepted.InboxItems {
			matches = matches || item.ItemID == source.item
		}
		if matches {
			return f.OperationID, f.ConversationSequence - 1
		}
	}
	return "", 0
}

// An original request without a qualified admission/result remains unobserved;
// never substitute a different turn from the same conversation.
func (s *Store) noteDiscordOriginUnobserved(source discordSource) {
	st := discordState
	st.mu.Lock()
	report := false
	for key, current := range st.sources {
		if current.item == source.item && !current.outputUnobserved {
			current.outputUnobserved = true
			st.sources[key] = current
			report = true
		}
	}
	st.mu.Unlock()
	if report {
		s.log.Warn("conversation.discord.origin_output_unobserved", "module", "conversation", "item_id", source.item, "conversation_id", source.conversation, "effect", "original reply is not projected without its accepted operation identity", "cause", "original accepted operation or terminal result is not yet available")
	}
}

func sameDiscordOriginDestination(a, b seam.DiscordDestination) bool {
	return a.IntegrationID == b.IntegrationID && a.BotID == b.BotID && a.OperatorID == b.OperatorID && a.DMChannelID == b.DMChannelID && a.BindingRev == b.BindingRev
}

func (s *Store) logDiscordOriginFailure(source discordSource, err error) {
	s.log.Warn("conversation.discord.origin_output_unavailable", "module", "conversation", "item_id", source.item, "conversation_id", source.conversation, "cause", err.Error(), "effect", "this original reply is retained for retry; other origins remain eligible")
}
