package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) admitRunApproval(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, raw []byte, requestDigest string, proposal Proposal) (seam.ReviewActionReceipt, error) {
	receipt := newRunEffects(proposal)
	prior, err := h.latestReceipt(string(proposal.ID), "", "approve", "reconcile", "repair_index")
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return seam.ReviewActionReceipt{}, err
	}
	if prior != "" {
		receipt, err = decodeRunEffects(prior, proposal)
		if err != nil {
			return seam.ReviewActionReceipt{}, err
		}
		for i := range receipt.Repositories {
			item := &receipt.Repositories[i]
			if item.State == "completed" {
				continue
			} // Historical successful effects never get committed again.
			observation, err := ObserveLanding(ctx, runRepositoryProposal(proposal, i), item.Landing)
			if err != nil {
				return seam.ReviewActionReceipt{}, fmt.Errorf("review: %s: %w", item.LocationID, err)
			}
			switch observation.State {
			case "landed":
				item.State, item.Landing.IndexApplied, item.Reason = "completed", true, ""
			case "not_applied":
				item.State, item.Landing, item.Reason = "pending", LandingReceipt{}, ""
			default:
				return seam.ReviewActionReceipt{}, fmt.Errorf("review: %s: %s; reconcile this exact repository before another effect", item.LocationID, observation.Reason)
			}
		}
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: "approve", State: "queued", RepositoryResults: receipt.project()}
	var replay seam.ReviewActionReceipt
	var replayed bool
	err = h.book.with(func() error {
		var e error
		if replay, replayed, e = h.book.replayLocked(endpoint, command, requestDigest, "review: changed same-command replay"); replayed || e != nil {
			return e
		}
		row, _, e := h.reviewTargetLocked(endpoint, command, true)
		if e != nil {
			return e
		}
		if prior != "" {
			last, e := h.book.latestAction(string(proposal.ID), "", "approve", "reconcile", "repair_index")
			if e != nil {
				return e
			}
			if last.Receipt != prior {
				return errors.New("review: repository effect receipts changed during approval recovery")
			}
		}
		if _, e = h.book.addAction(actionRow{Task: string(reply.TaskID), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(proposal.ID), RequestDigest: requestDigest, Action: "approve", Request: string(raw), State: "queued", Receipt: string(encoded)}); e != nil {
			return e
		}
		h.book.move(row, "approved")
		return nil
	})
	if replayed || err != nil {
		return replay, err
	}
	h.notify()
	return reply, nil
}
