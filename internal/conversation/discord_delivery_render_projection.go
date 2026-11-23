package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// discordProjectionThrough rebuilds the in-process projection from transcript
// frames only. Message bodies remain in the transcript, not in delivery facts.
func discordProjectionThrough(ctx context.Context, delivery seam.DiscordDelivery, cursorStart int64) (discordProjection, error) {
	from := cursorStart
	if delivery.OperationID != "" {
		for _, frame := range journalFramesAfter(string(delivery.ConversationID), 0) {
			if frame.OperationID == delivery.OperationID {
				from = frame.ConversationSequence - 1
				break
			}
		}
	}
	p := discordProjection{OperationID: delivery.OperationID, AttachmentID: delivery.AttachmentID,
		ThroughSequence: from, Revision: delivery.ProjectionRev, RemoteIDs: []string{}}
	scanned := from
	coveredFrameFound := false
	for scanned < delivery.ThroughSequence {
		before := scanned
		frames, err := readDiscordFrames(ctx, delivery.ConversationID, scanned, 250)
		if err != nil {
			return p, err
		}
		if len(frames) == 0 {
			return p, fmt.Errorf("conversation: Discord transcript has no frame before covered sequence %d", delivery.ThroughSequence)
		}
		var operationFrames []seam.ConversationFrame
		for _, frame := range frames {
			if frame.ConversationSequence > delivery.ThroughSequence {
				break
			}
			scanned = frame.ConversationSequence
			if frame.ConversationSequence == delivery.Sequence && frame.FrameID == delivery.FrameID && frame.OperationID == delivery.OperationID {
				coveredFrameFound = true
			}
			if delivery.OperationID == "" || frame.OperationID == delivery.OperationID {
				operationFrames = append(operationFrames, frame)
			}
		}
		if len(operationFrames) > 0 {
			next := projectDiscordFrames(p, operationFrames)
			if next.ThroughSequence > p.ThroughSequence {
				p = next
			}
		}
		if scanned <= before {
			return p, fmt.Errorf("conversation: Discord projection could not advance toward covered sequence %d", delivery.ThroughSequence)
		}
	}
	if p.ThroughSequence != delivery.ThroughSequence {
		return p, fmt.Errorf("conversation: Discord projection ends at %d, expected %d", p.ThroughSequence, delivery.ThroughSequence)
	}
	if !coveredFrameFound {
		return p, fmt.Errorf("conversation: Discord frame %s at covered sequence %d is not present in this process", delivery.FrameID, delivery.ThroughSequence)
	}
	return p, nil
}

func renderDiscordDeliveryFromTranscript(ctx context.Context, delivery seam.DiscordDelivery, cursorStart int64,
	nonces []string, finished bool) (discordProjection, []seam.DiscordRenderChunk, error) {
	if finished {
		return renderCommittedDiscordProjection(ctx, delivery, nonces)
	}
	p, err := discordProjectionThrough(ctx, delivery, cursorStart)
	if err != nil {
		return p, nil, err
	}
	if p.Finished != finished {
		return p, nil, fmt.Errorf("conversation: Discord projection final state changed while restoring delivery")
	}
	chunks := renderDiscordChunks(p.Content, p.Attachments, p.Finished, delivery.DeliveryID)
	if len(nonces) > 0 {
		if len(chunks) != len(nonces) {
			return p, nil, fmt.Errorf("conversation: restored Discord projection has %d chunks, expected %d", len(chunks), len(nonces))
		}
		for i := range chunks {
			chunks[i].Nonce = nonces[i]
		}
	}
	return p, chunks, nil
}

func renderCommittedDiscordProjection(ctx context.Context, delivery seam.DiscordDelivery, nonces []string) (discordProjection, []seam.DiscordRenderChunk, error) {
	files, err := settledFiles()
	if err != nil {
		return discordProjection{}, nil, err
	}
	ref, err := files.readTranscriptRef(ctx, string(delivery.ConversationID), "result", string(delivery.OperationID))
	if err != nil {
		return discordProjection{}, nil, err
	}
	payload, err := files.ReadEntry(ctx, string(delivery.ConversationID), ref)
	if err != nil {
		return discordProjection{}, nil, err
	}
	var result seam.Result
	if err := json.Unmarshal(payload, &result); err != nil {
		return discordProjection{}, nil, fmt.Errorf("conversation: committed Discord result is unreadable: %w", err)
	}
	p := discordProjection{OperationID: delivery.OperationID, AttachmentID: delivery.AttachmentID, ThroughSequence: delivery.ThroughSequence,
		Revision: delivery.ProjectionRev, RemoteIDs: append([]string{}, delivery.RemoteMessageIDs...), Finished: true,
		Frame: seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: delivery.ConversationID, FrameID: delivery.FrameID,
			ConversationSequence: delivery.Sequence}, OperationID: delivery.OperationID}}
	p.Content, p.Attachments, err = discordTerminalContent(result, delivery.ConversationID)
	if err != nil {
		return p, nil, err
	}
	chunks := renderDiscordChunks(p.Content, p.Attachments, true, delivery.DeliveryID)
	if len(nonces) > 0 {
		if len(chunks) != len(nonces) {
			return p, nil, fmt.Errorf("conversation: restored Discord result has %d chunks, expected %d", len(chunks), len(nonces))
		}
		for i := range chunks {
			chunks[i].Nonce = nonces[i]
		}
	}
	return p, chunks, nil
}
