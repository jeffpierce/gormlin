package review

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Query answers a review read. Every proposal it returns carries the host's
// needs_person, decided after the proposal's state is final for this read.
func (h *Host) Query(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
	if reply, mine, err := h.shownQuery(ctx, query); mine {
		return reply, err
	}
	if err := h.ready(ctx, string(seam.SchemaReviewQuery)+" "+string(query.Action)); err != nil {
		return seam.ReviewReply{}, err
	}
	reply, err := h.read(ctx, endpoint, query)
	if err == nil {
		h.markReply(ctx, &reply)
	}
	return reply, err
}

func (h *Host) read(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
	if query.Action == "revert_recovery" {
		return h.inspectRevert(ctx, endpoint, query)
	}
	if query.Action == "recovery" {
		return h.inspectRecovery(ctx, endpoint, query)
	}
	reply, err := h.Store.Query(ctx, endpoint, query)
	if err != nil || reply.Proposal == nil {
		return reply, err
	}
	var recent []actionRow
	err = h.book.with(func() error {
		row, e := h.book.proposal(string(query.ProposalID), string(endpoint.PrincipalID))
		if e != nil {
			return e
		}
		reply.Proposal.State, reply.Proposal.Revision = seam.ReviewProposalState(row.Proposal.State), row.Proposal.Revision
		for i := len(h.book.actions) - 1; i >= 0 && len(recent) < 20; i-- {
			a := h.book.actions[i]
			if a.ProposalID == string(query.ProposalID) {
				recent = append(recent, *a)
			}
		}
		return nil
	})
	if err != nil {
		return reply, err
	}
	for _, saved := range recent {
		action := seam.ReviewActionReceipt{TaskID: seam.OpaqueID(saved.Task), CommandID: seam.OpaqueID(saved.Command),
			ProposalID: seam.OpaqueID(saved.ProposalID), Action: seam.ReviewCommandAction(saved.Action), State: seam.ReviewActionState(saved.State), Error: saved.Error}
		if action.Action == "request_changes" {
			resource, err := h.readFeedbackResource(ctx, action.TaskID)
			if err != nil {
				return reply, err
			}
			observed, err := h.feedback.observeExecution(ctx, resource)
			if err != nil {
				return reply, err
			}
			action.Feedback = &observed
			if observed.ExecutionState == "interrupted" {
				action.State, action.Error = "interrupted", observed.ExecutionDetail
			}
			reply.Actions = append(reply.Actions, action)
			continue
		}
		if reply.Proposal.Origin != nil && reply.Proposal.Origin.Kind == "run_review_set" {
			var receipt RunEffectReceipt
			if err := json.Unmarshal([]byte(saved.Receipt), &receipt); err != nil {
				return reply, err
			}
			action.RepositoryResults = receipt.project()
			reply.Actions = append(reply.Actions, action)
			continue
		}
		var landing LandingReceipt
		if err := json.Unmarshal([]byte(saved.Receipt), &landing); err != nil {
			return reply, err
		}
		action.Commit = landing.Commit
		reply.Actions = append(reply.Actions, action)
	}
	// Observation can reopen a lost feedback target. Return its current state
	// in this same refresh, not a stale changes_requested projection.
	err = h.book.with(func() error {
		row, e := h.book.proposal(string(query.ProposalID), string(endpoint.PrincipalID))
		if e == nil {
			reply.Proposal.State, reply.Proposal.Revision = seam.ReviewProposalState(row.Proposal.State), row.Proposal.Revision
		}
		return e
	})
	return reply, err
}
