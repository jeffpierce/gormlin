package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Discord frame reads, projection updates and delivery creation form one
// process-local transaction. It prevents two host ticks from minting separate
// delivery IDs for the same transcript tail.
var discordProjectionCreationMu sync.Mutex

type discordProjection struct {
	OperationID     seam.OpaqueID
	AttachmentID    seam.OpaqueID
	ThroughSequence int64
	Revision        int64
	Content         string
	Attachments     []seam.DiscordRenderAttachment
	RemoteIDs       []string
	Finished        bool
	Frame           seam.ConversationFrame
}

func validateDiscordDestination(d seam.DiscordDestination) error {
	if d.IntegrationID == "" || d.BotID == "" || d.OperatorID == "" || d.DMChannelID == "" || d.BindingRev < 1 || d.ConfigRev < 1 {
		return admissionProtocol("discord_destination_invalid", "Discord frame delivery requires an exact bound destination and observed revisions.")
	}
	return nil
}

// ensureDiscordCursor activates the cursor of the exact current Main and
// destination, deactivating any other, and returns its through sequence. A new
// cursor starts at the conversation's current head so only later output is sent.
func ensureDiscordCursor(ctx context.Context, endpoint seam.SurfaceEndpoint, d seam.DiscordDestination,
	conversationID seam.OpaqueID) (seam.ConversationAttachment, int64, error) {
	attachment, err := openAttachment(ctx, endpoint, conversationID)
	if err != nil {
		return attachment, 0, err
	}
	key := discordCursorKey{endpoint.EndpointID, d.IntegrationID, conversationID, d.BindingRev}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	for k, c := range st.cursors {
		if k != key && k.endpoint == endpoint.EndpointID && k.integration == d.IntegrationID && c.active {
			c.active = false
		}
	}
	if c, ok := st.cursors[key]; ok {
		c.attachment, c.active = attachment.AttachmentID, true
		return attachment, c.through, nil
	}
	through, err := discordFramesHead(ctx, conversationID)
	if err != nil {
		return attachment, 0, err
	}
	st.cursors[key] = &discordCursor{attachment: attachment.AttachmentID, start: through, through: through, active: true}
	return attachment, through, nil
}

// readDiscordUnresolved returns the oldest nonterminal delivery pinned to this
// remote binding. A pending delivery is ready only after its durable backoff.
func readDiscordUnresolved(endpoint seam.SurfaceEndpoint, d seam.DiscordDestination) (*seam.DiscordDelivery, bool) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	var found *discordRecord
	for _, r := range st.orderedDeliveries(endpoint.EndpointID) {
		x := r.delivery
		if x.Destination.IntegrationID != d.IntegrationID || x.Destination.BotID != d.BotID || x.Destination.OperatorID != d.OperatorID ||
			x.Destination.DMChannelID != d.DMChannelID || x.Destination.BindingRev != d.BindingRev ||
			!discordDeliveryBlocksProjection(x, discordRerouteBook.to) {
			continue
		}
		found = r // newest first, so the last match is the oldest
	}
	// An uncertain reroute append has not published a delivery row yet. Keep
	// its reserved identity and destination blocking reprojection until the
	// exact transcript fact is reconciled or the append safely succeeds.
	for _, reservation := range discordRerouteBook.reservations {
		x := reservation.delivery
		if x.EndpointID == "" || x.Destination.IntegrationID != d.IntegrationID || x.Destination.BotID != d.BotID ||
			x.Destination.OperatorID != d.OperatorID || x.Destination.DMChannelID != d.DMChannelID || x.Destination.BindingRev != d.BindingRev {
			continue
		}
		if found == nil || x.CreatedAt.Before(found.delivery.CreatedAt) {
			found = &discordRecord{delivery: x, created: x.CreatedAt}
		}
	}
	if found == nil {
		return nil, false
	}
	out := found.delivery
	if out.Status != "pending" || (!out.NextAttemptAt.IsZero() && out.NextAttemptAt.After(time.Now())) {
		return &out, false
	}
	return &out, true
}

func discordDeliveryBlocksProjection(d seam.DiscordDelivery, reroutedTo map[seam.OpaqueID]seam.OpaqueID) bool {
	switch d.Status {
	case "pending", "sending", "failed", "interrupted", "unknown":
		return true
	case "rerouted":
		// Keep a prior binding from recreating this output while the replacement
		// is pending or unresolved. A delivered replacement releases the old
		// cursor; an incomplete reroute chain remains blocked.
		seen := map[seam.OpaqueID]bool{d.DeliveryID: true}
		next := reroutedTo[d.DeliveryID]
		for next != "" && !seen[next] {
			seen[next] = true
			st := discordState
			row := st.deliveries[next]
			if row == nil {
				return true
			}
			if row.delivery.Status == "delivered" {
				return false
			}
			if row.delivery.Status != "rerouted" {
				return true
			}
			next = reroutedTo[next]
		}
		return true
	default:
		return false
	}
}

func readDiscordProjection(endpoint seam.SurfaceEndpoint, d seam.DiscordDestination, conversationID seam.OpaqueID, cursorThrough int64) (discordProjection, bool) {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	var best *discordProjection
	for k, p := range st.projections {
		if k.endpoint == endpoint.EndpointID && k.integration == d.IntegrationID && k.conversation == conversationID && k.binding == d.BindingRev &&
			!p.Finished && p.ThroughSequence >= cursorThrough && (best == nil || p.ThroughSequence > best.ThroughSequence) {
			best = p
		}
	}
	if best == nil {
		return discordProjection{ThroughSequence: cursorThrough, RemoteIDs: []string{}}, false
	}
	out := *best
	if out.RemoteIDs == nil {
		out.RemoteIDs = []string{}
	}
	return out, true
}

func projectDiscordFrames(p discordProjection, frames []seam.ConversationFrame) discordProjection {
	for _, frame := range frames {
		if p.OperationID != "" && frame.OperationID != p.OperationID {
			break
		}
		p.OperationID = frame.OperationID
		p.ThroughSequence = frame.ConversationSequence
		if frame.SchemaVersion == seam.SchemaHostPromptMetadata || frame.EventKey == "host-sent-keyframe" {
			continue
		}
		p.Frame = frame
		switch frame.SchemaVersion {
		case seam.SchemaStreamEvent:
			var event seam.StreamEvent
			if json.Unmarshal(frame.Payload, &event) != nil {
				p.Content += "\n[Unreadable conversation event]"
				continue
			}
			if event.EventType == seam.StreamContentDelta && event.Delta != nil {
				p.Content += discordText(event.Delta)
			}
		case seam.SchemaResult:
			var result seam.Result
			if json.Unmarshal(frame.Payload, &result) != nil {
				p.Content += "\n[The conversation result could not be read]"
			} else if result.Response != nil {
				p.Content = discordText(result.Response)
				p.Attachments = discordAttachments(result.Response)
			}
			p.Finished = true
		case seam.SchemaErrorEvent:
			p.Content += "\n[The agent could not complete this message.]"
			p.Finished = true
		}
	}
	return p
}

func saveDiscordProjection(endpoint seam.SurfaceEndpoint, d seam.DiscordDestination, conversationID seam.OpaqueID, p discordProjection) {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	copied := p
	st.projections[discordProjectionKey{endpoint.EndpointID, d.IntegrationID, conversationID, p.OperationID, d.BindingRev}] = &copied
}

func createDiscordDelivery(endpoint seam.SurfaceEndpoint, d seam.DiscordDestination, conversationID seam.OpaqueID, p discordProjection, cursorStart int64) (seam.DiscordDelivery, error) {
	p.Revision++
	deliveryID := seam.NewOpaqueID()
	chunks := renderDiscordChunks(p.Content, p.Attachments, p.Finished, deliveryID)
	now := time.Now().UTC()
	delivery := seam.DiscordDelivery{DeliveryID: deliveryID, EndpointID: endpoint.EndpointID, AttachmentID: p.AttachmentID,
		ConversationID: conversationID, FrameID: p.Frame.FrameID, Sequence: p.Frame.ConversationSequence,
		OperationID: p.OperationID, Destination: d, ProjectionRev: p.Revision, ThroughSequence: p.ThroughSequence,
		Chunks: chunks, RemoteMessageIDs: p.RemoteIDs, Status: "pending", CreatedAt: now, UpdatedAt: now}
	if delivery.AttachmentID == "" {
		return delivery, fmt.Errorf("conversation: Discord delivery has no retained attachment")
	}
	st := discordState
	st.mu.Lock()
	st.deliveries[deliveryID] = &discordRecord{delivery: delivery, created: now, final: p.Finished}
	st.mu.Unlock()
	discordRerouteBook.mu.Lock()
	discordRerouteBook.starts[deliveryID] = cursorStart
	discordRerouteBook.mu.Unlock()
	saveDiscordProjection(endpoint, d, conversationID, p)
	return delivery, nil
}

// renderDiscordChunks is the one render of a reply into Discord messages: the
// first delivery of a reply and the re-send after a restart (discord_resend.go)
// both come through it, so the same reply gives the same chunks.
func renderDiscordChunks(content string, attachments []seam.DiscordRenderAttachment, finished bool, deliveryID seam.OpaqueID) []seam.DiscordRenderChunk {
	if finished && content == "" {
		content = "The message completed without a text response."
	}
	chunks := discordChunks(content, deliveryID)
	for _, attachment := range attachments {
		label := attachment.Filename
		if label == "" {
			label = "file"
		}
		ordinal := len(chunks)
		chunks = append(chunks, seam.DiscordRenderChunk{Ordinal: ordinal, Nonce: discordChunkNonce(deliveryID, ordinal), Content: "Attachment: " + label, Attachments: []seam.DiscordRenderAttachment{attachment}})
	}
	return chunks
}

func discordChunks(content string, deliveryID seam.OpaqueID) []seam.DiscordRenderChunk {
	const chunkLimit = 1900
	runes := []rune(content)
	chunks := make([]seam.DiscordRenderChunk, 0, (len(runes)+chunkLimit-1)/chunkLimit)
	for start, ordinal := 0, 0; start < len(runes); ordinal++ {
		end := start + chunkLimit
		if end > len(runes) {
			end = len(runes)
		}
		body := string(runes[start:end])
		chunks = append(chunks, seam.DiscordRenderChunk{Ordinal: ordinal, Nonce: discordChunkNonce(deliveryID, ordinal), Content: body})
		start = end
	}
	return chunks
}

func discordChunkNonce(deliveryID seam.OpaqueID, ordinal int) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", string(deliveryID), ordinal)))
	return hex.EncodeToString(digest[:12])
}
