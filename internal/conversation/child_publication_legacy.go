package conversation

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A legacy publication receipt predates the durable activation boundary. Only
// an unedited, committed parent item carrying this exact result proves delivery.
func (s *Store) legacyChildPublicationDelivered(ctx context.Context, obs seam.ChildResultObservation, pub seam.ChildResultPublication) (bool, error) {
	wake := pub.Wake
	if obs.ResultID == "" || obs.ReceiptID == "" || pub.ResultID != obs.ResultID || pub.ResultReceiptID != obs.ReceiptID ||
		wake.WorkOriginID == "" || wake.Producer != obs.Producer || wake.Source.ConversationID != obs.Parent.ConversationID || wake.Source.StandingAgentID != obs.Parent.StandingAgentID ||
		wake.ParentWorkOriginID == nil || *wake.ParentWorkOriginID != obs.ChildWorkOriginID || wake.Destination.ConversationID == "" {
		return false, nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return false, err
	}
	current, err := readCoordinate(ctx, wake.Destination.ConversationID)
	if err != nil {
		return false, err
	}
	if current.ConversationID != wake.Destination.ConversationID || current.StandingAgentID != wake.Destination.StandingAgentID {
		return false, nil
	}
	_, _, successors, err := childResultDestination(ctx, current)
	if err != nil {
		return false, err
	}
	ids := []seam.OpaqueID{current.ConversationID}
	for id := range successors {
		ids = append(ids, id)
	}
	for _, id := range ids {
		found, err := files.committedLegacyChildResult(ctx, id, obs, wake.WorkOriginID)
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}

func (f *TranscriptFiles) committedLegacyChildResult(ctx context.Context, conversation seam.OpaqueID, obs seam.ChildResultObservation, itemID seam.OpaqueID) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(string(conversation))
	if err != nil {
		return false, err
	}
	projection, err := projectCommitted(string(conversation), state.ordered)
	if err != nil {
		return false, err
	}
	for _, line := range state.ordered {
		if line.Kind != "message" || line.Role != "user" || line.Message == nil || !projection.entries[line.EntryID] {
			continue
		}
		for _, item := range line.Message.InboxItems {
			if item.ItemID != itemID || item.ConversationID != conversation || item.Origin != seam.InboxOriginAgent || item.EditedBy != "" ||
				item.SourceRef != restartSourceRefPrefix+string(obs.ResultID) || item.ChildResult == nil ||
				item.ChildResult.Kind != seam.InboxChildResultV1 || item.ChildResult.ResultID != obs.ResultID || len(item.Content.Blocks) != 1 || item.Content.Blocks[0].Type != seam.ContentBlockText {
				continue
			}
			var input seam.ChildResultInput
			if json.Unmarshal([]byte(item.Content.Blocks[0].Text), &input) != nil || input.SchemaVersion != seam.ChildResultInputSchema {
				continue
			}
			actual, _ := json.Marshal(input.Observation.ChildResultObservation)
			shaped, _ := json.Marshal(shapeChildDelivery(obs).ChildResultObservation)
			legacy, _ := json.Marshal(obs)
			if bytes.Equal(actual, shaped) || bytes.Equal(actual, legacy) {
				return true, nil
			}
		}
	}
	return false, nil
}
