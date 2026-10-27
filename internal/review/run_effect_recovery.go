package review

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) reconcileRunEffects(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, proposal Proposal, reverting bool) (seam.ReviewActionReceipt, error) {
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	requestDigest := digest(raw)
	if err := h.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: command.Action, State: "reconciling"}
	if command.Action == "repair_index" {
		reply.State = "repairing_index"
	}
	if reverting {
		reply.State = "repairing_revert"
	}
	var replay seam.ReviewActionReceipt
	var replayed bool
	var receipt RunEffectReceipt
	err = h.book.with(func() error {
		var e error
		if replay, replayed, e = h.book.replayLocked(endpoint, command, requestDigest, "review: changed same-command replay"); replayed || e != nil {
			return e
		}
		row, e := h.book.proposal(string(proposal.ID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		state := row.Proposal.State
		allowed := state == "failed" || state == "uncertain" || state == "partially_landed"
		if reverting {
			allowed = state == "revert_uncertain" || state == "partially_reverted"
		}
		if !allowed || row.Proposal.Revision != command.Revision || proposal.reviewDigest() != command.Digest || command.LocationID != "" {
			return errors.New("review: whole-run recovery target changed")
		}
		if h.book.countActions(string(proposal.ID), activeEffectStates...) != 0 {
			return errors.New("review: an exact whole-run action is still active")
		}
		kinds := []string{"approve", "reconcile", "repair_index"}
		if reverting {
			kinds = []string{"revert", "reconcile_revert", "repair_revert"}
		}
		last, e := h.book.latestAction(string(proposal.ID), "", kinds...)
		if e != nil {
			return e
		}
		if receipt, e = decodeRunEffects(last.Receipt, proposal); e != nil {
			return e
		}
		_, e = h.book.addAction(actionRow{Task: string(reply.TaskID), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(proposal.ID), RequestDigest: requestDigest, Action: command.Action, Request: string(raw), State: reply.State, Receipt: last.Receipt})
		return e
	})
	if replayed || err != nil {
		return replay, err
	}
	observation := observeRunEffects(ctx, proposal, &receipt, reverting, command.Action == "repair_index" || command.Action == "repair_revert")
	reply.RepositoryResults = observation.RepositoryResults
	reply.State, _ = runEffectState(receipt, reverting)
	return reply, h.settleRunEffects(string(reply.TaskID), proposal, receipt, reverting)
}
