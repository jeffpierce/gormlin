package review

import (
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptFeedbackLocked is called before the host admits new work. Wakes
// are process-local: never replay an uncertain previous-process delivery.
func (s *Store) interruptFeedbackLocked() error {
	for _, action := range s.book.actions {
		if action.Action != "request_changes" || action.State != "queued" {
			continue
		}
		if err := s.book.interruptFeedbackActionLocked(action, "The feedback inbox belonged to a stopped process. Its execution outcome is unknown. Inspect the conversation before requesting changes again."); err != nil {
			return err
		}
	}
	return nil
}

func (b *book) interruptFeedbackActionLocked(action *actionRow, detail string) error {
	var resource FeedbackResource
	if err := json.Unmarshal([]byte(action.Receipt), &resource); err != nil {
		return err
	}
	if resource.Delivery.ExecutionStage == "" || resource.Delivery.ExecutionStage == "delivery" {
		resource.Delivery.ExecutionStage = "queued"
	}
	resource.Delivery.ExecutionState = "interrupted"
	resource.Delivery.ExecutionDetail = detail
	raw, err := json.Marshal(resource)
	if err != nil {
		return err
	}
	row, err := b.proposal(action.ProposalID, "")
	if err != nil {
		return err
	}
	b.setAction(action, "interrupted", string(raw), detail)
	replaced := false
	for _, candidate := range b.proposals {
		if candidate.Proposal.SupersedesProposalID == row.Proposal.ID {
			replaced = true
			break
		}
	}
	if !replaced && row.Proposal.State == "changes_requested" && row.Proposal.Revision == resource.Command.Revision+1 {
		b.move(row, "proposed")
	}
	b.log.Warn("review feedback interrupted", "module", "review", "proposal_id", action.ProposalID, "task_id", action.Task, "work_origin_id", resource.Delivery.WorkOriginID, "cause", detail, "effect", "proposal review reopened; no feedback replayed")
	return nil
}

func (a *FeedbackAuthority) interruptFeedback(resource FeedbackResource, detail string) (seam.ReviewFeedbackReceipt, error) {
	out := resource.Delivery
	err := a.store.book.with(func() error {
		action, err := a.store.book.actionByTask(string(resource.Producer.ResourceID))
		if err != nil {
			return err
		}
		if action.State == "queued" {
			// Preserve observed acceptance/result identity before interrupting.
			encoded, encodeErr := json.Marshal(resource)
			if encodeErr != nil {
				return encodeErr
			}
			action.Receipt = string(encoded)
			if err = a.store.book.interruptFeedbackActionLocked(action, detail); err != nil {
				return err
			}
		}
		var saved FeedbackResource
		if err = json.Unmarshal([]byte(action.Receipt), &saved); err != nil {
			return err
		}
		out = saved.Delivery
		return nil
	})
	return out, err
}
