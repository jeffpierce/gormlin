package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) admitRunRevert(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, proposal Proposal) (seam.ReviewActionReceipt, error) {
	allowed := proposal.State == "landed" || proposal.State == "partially_landed" || proposal.State == "partially_reverted" || proposal.State == "revert_uncertain"
	if !allowed || proposal.Revision != command.Revision || proposal.reviewDigest() != command.Digest || command.LocationID != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: explicit inverse requires the exact current whole-run effect")
	}
	action := "approve"
	resuming := proposal.State == "partially_reverted" || proposal.State == "revert_uncertain"
	if resuming {
		action = "revert"
	}
	receipt, err := h.readRunEffects(ctx, proposal, action)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if !resuming {
		_ = observeRunEffects(ctx, proposal, &receipt, false, false)
	}
	selected := 0
	for i := range receipt.Repositories {
		item := &receipt.Repositories[i]
		if resuming && item.Revert != nil {
			if item.State == "completed" {
				continue
			}
			observation, err := ObserveRevert(ctx, runRepositoryProposal(proposal, i), *item.Revert)
			if err != nil {
				return seam.ReviewActionReceipt{}, fmt.Errorf("review: %s: %w", item.LocationID, err)
			}
			if observation.State == "reverted" {
				item.State, item.Revert.IndexApplied, item.Revert.WorkingApplied = "completed", true, true
				continue
			}
			if observation.State != "not_applied" {
				return seam.ReviewActionReceipt{}, fmt.Errorf("review: %s: %s; reconcile this inverse before another effect", item.LocationID, observation.Reason)
			}
			item.State, item.Reason = "pending", ""
			selected++
			continue
		}
		if resuming && item.State != "not_applied" {
			observation, err := ObserveLanding(ctx, runRepositoryProposal(proposal, i), item.Landing)
			if err != nil {
				item.State, item.Reason = "uncertain", err.Error()
				continue
			}
			if observation.State == "landed" {
				item.State = "completed"
			} else if observation.State == "not_applied" {
				item.State = "not_applied"
			} else {
				item.State, item.Reason = "uncertain", observation.Reason
			}
		}
		if item.State != "completed" {
			if item.State != "not_applied" {
				item.State, item.Reason = "uncertain", "Original landing unresolved; no inverse attempted: "+item.Reason
			}
			continue
		}
		inverse, err := CaptureInverse(ctx, runRepositoryProposal(proposal, i), item.Landing)
		if err != nil {
			return seam.ReviewActionReceipt{}, fmt.Errorf("review: %s: %w", item.LocationID, err)
		}
		item.Revert = &RevertReceipt{Snapshot: inverse, OriginalCommit: item.Landing.Commit, LandingReceipt: LandingReceipt{Ref: item.Landing.Ref}}
		item.State, item.Reason = "pending", ""
		selected++
	}
	if selected == 0 {
		return seam.ReviewActionReceipt{}, errors.New("review: no proven landed repository has an unapplied explicit inverse")
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if err := h.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: "revert", State: "queued", RepositoryResults: receipt.project()}
	var replay seam.ReviewActionReceipt
	var replayed bool
	err = h.book.with(func() error {
		var e error
		if replay, replayed, e = h.book.replayLocked(endpoint, command, digest(raw), "review: changed same-command replay"); replayed || e != nil {
			return e
		}
		row, e := h.book.proposal(string(proposal.ID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		if row.Proposal.State != proposal.State || row.Proposal.Revision != command.Revision {
			return errors.New("review: whole-run inverse target changed during capture")
		}
		if h.book.countActions(string(proposal.ID), activeEffectStates...) != 0 {
			return errors.New("review: another whole-run effect is still active")
		}
		if _, e = h.book.addAction(actionRow{Task: string(reply.TaskID), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(proposal.ID), RequestDigest: digest(raw), Action: "revert", Request: string(raw), State: "queued", Receipt: string(encoded)}); e != nil {
			return e
		}
		h.book.move(row, "revert_queued")
		return nil
	})
	if replayed || err != nil {
		return replay, err
	}
	h.notify()
	return reply, nil
}
