package review

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retainFeedbackRequest queues the request-changes action and moves the
// proposal to changes_requested before the wake is admitted (the wake's
// producer validates against exactly that state). undo reverses both if the
// admission then fails, so a refused request leaves no queued action behind.
func (a *FeedbackAuthority) retainFeedbackRequest(endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, raw []byte, requestDigest string, task seam.OpaqueID, resource FeedbackResource) (undo func(), replay seam.ReviewActionReceipt, replayed bool, err error) {
	encoded, err := json.Marshal(resource)
	if err != nil {
		return nil, replay, false, err
	}
	b := a.store.book
	err = b.with(func() error {
		if saved := b.actionByCommand(string(endpoint.PrincipalID), string(command.CommandID)); saved != nil {
			if saved.RequestDigest != requestDigest {
				return errors.New("review: changed same-command replay")
			}
			replayed = true
			var e error
			replay, e = a.replayFeedbackLocked(context.Background(), saved.Task, command, saved.State)
			return e
		}
		row, e := b.proposal(string(command.ProposalID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		if row.Proposal.State != "proposed" || row.Proposal.Revision != command.Revision {
			return errors.New("review: request-changes target is stale or no longer proposed")
		}
		if _, e = b.addAction(actionRow{Task: string(task), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(command.ProposalID), RequestDigest: requestDigest, Action: command.Action, Request: string(raw), State: "queued", Receipt: string(encoded)}); e != nil {
			return e
		}
		b.move(row, "changes_requested")
		return nil
	})
	undo = func() {
		if rollbackErr := b.with(func() error {
			row, e := b.proposal(string(command.ProposalID), "")
			if e != nil {
				return e
			}
			b.dropAction(string(task))
			row.Proposal.State, row.Proposal.Revision = "proposed", command.Revision
			b.dirty[string(row.Proposal.RunID)] = struct{}{}
			return nil
		}); rollbackErr != nil {
			a.store.log.Error("review feedback request could not be withdrawn", "module", "review", "task_id", task, "cause", rollbackErr.Error())
		}
	}
	return undo, replay, replayed, err
}

// settleFeedbackDelivery retains the wake receipt on the queued action.
func (a *FeedbackAuthority) settleFeedbackDelivery(task seam.OpaqueID, resource FeedbackResource) error {
	encoded, err := json.Marshal(resource)
	if err != nil {
		return err
	}
	if err = a.lifetime.Err(); err != nil {
		return err
	}
	return a.store.book.with(func() error {
		act, e := a.store.book.actionByTask(string(task))
		if e != nil {
			return e
		}
		a.store.book.setAction(act, act.State, string(encoded), act.Error)
		return nil
	})
}
