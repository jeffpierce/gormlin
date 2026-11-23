package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// VerifyJobResultPreserved requires the exact original job-result payload in
// a committed parent message. A source label, queued wake, or operator edit
// alone is not evidence that the original result was delivered.
func (s *Store) VerifyJobResultPreserved(ctx context.Context, record seam.JobResultOutboxRecord) error {
	result := record.Result
	if record.ResultID == "" || result.Source.JobID == "" || result.Source.JobAttemptID == "" || result.Parent.Conversation.ConversationID == "" {
		return fmt.Errorf("retained job-result identity is incomplete")
	}
	_, chain, err := s.jobResultChain(ctx, result.Parent.Conversation)
	if err != nil {
		return fmt.Errorf("check result destination chain: %w", err)
	}
	prepared, published, _, withdrawn, err := s.jobWakeHistory(ctx, chain, record.ResultID)
	if err != nil {
		return fmt.Errorf("read exact result publication: %w", err)
	}
	if withdrawn || prepared == nil || prepared.Command == nil || prepared.Publication == nil || published == nil {
		return fmt.Errorf("the original job result has not been confirmed delivered")
	}
	if record.Publication != nil && !reflect.DeepEqual(*record.Publication, *published) {
		return fmt.Errorf("retained publication conflicts with its job")
	}
	input, err := jobResultInput(result)
	if err != nil {
		return err
	}
	itemID := published.Wake.WorkOriginID
	ref := jobs.JobResultSourceRef(result.Source.JobID)
	if itemID == "" || published.ResultID != record.ResultID || prepared.ItemID != itemID || prepared.Command.InboxSourceRef != ref ||
		prepared.Command.Source != result.Parent.Conversation || !reflect.DeepEqual(prepared.Command.Input, input) {
		return fmt.Errorf("result publication does not match the retained job result")
	}
	for _, id := range chain {
		found, err := s.committedOriginalJobResult(ctx, id, itemID, ref, input)
		if err != nil {
			return fmt.Errorf("read committed result in conversation %s: %w", id, err)
		}
		if found {
			return nil
		}
	}
	return fmt.Errorf("the original job result has not been confirmed delivered")
}

func (s *Store) committedOriginalJobResult(ctx context.Context, id, itemID seam.OpaqueID, ref string, input seam.Content) (bool, error) {
	files, err := s.archiveTranscriptView(id)
	if err != nil {
		return false, err
	}
	defer files.lockConv(string(id), "job_delete_evidence")()
	_, path, transcriptID, err := files.state(string(id))
	if err != nil {
		return false, err
	}
	state, err := readTranscriptFile(path, string(id), transcriptID, true)
	if err != nil {
		return false, err
	}
	projection, err := projectCommitted(string(id), state.ordered)
	if err != nil {
		return false, err
	}
	for _, line := range state.ordered {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if line.Kind != "message" || line.Message == nil || !projection.entries[line.EntryID] {
			continue
		}
		if line.Role == "user" {
			var delivered seam.Content
			if err := json.Unmarshal(line.Message.Content, &delivered); err != nil {
				return false, fmt.Errorf("committed parent message content is unreadable: %w", err)
			}
			for _, item := range line.Message.InboxItems {
				if item.ItemID == itemID && item.SourceRef == ref && item.Origin == "job" && item.EditedBy == "" && reflect.DeepEqual(item.Content, input) && containsJobResultContent(delivered, input) {
					return true, nil
				}
			}
		}
		if line.Message.WorkingTurns == nil {
			continue
		}
		for _, turn := range line.Message.WorkingTurns.Turns {
			for _, link := range turn.ControlLinks {
				start, count := link.InboxBlockStart, link.InboxBlockCount
				if link.InboxItemID == itemID && link.InboxSourceRef == ref && link.InboxOrigin == "job" && link.InboxEditedBy == "" && link.InboxDeliveryState == seam.InboxStateDelivered && start >= 0 && count > 0 && start <= len(turn.Content.Blocks) && count <= len(turn.Content.Blocks)-start && reflect.DeepEqual(seam.Content{Blocks: turn.Content.Blocks[start : start+count]}, input) {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func containsJobResultContent(delivered, expected seam.Content) bool {
	if len(expected.Blocks) == 0 || len(expected.Blocks) > len(delivered.Blocks) {
		return false
	}
	for start := 0; start+len(expected.Blocks) <= len(delivered.Blocks); start++ {
		if reflect.DeepEqual(delivered.Blocks[start:start+len(expected.Blocks)], expected.Blocks) {
			return true
		}
	}
	return false
}
