package review

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) Query(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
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
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Close()
	if err := h.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		return reply, err
	}
	if err := tx.QueryRow(ctx, `SELECT state,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(query.ProposalID), string(endpoint.PrincipalID)).Scan(&reply.Proposal.State, &reply.Proposal.Revision); err != nil {
		return reply, err
	}
	rows, err := tx.Query(ctx, `SELECT task_id,command_id,proposal_id,action,state,receipt_json,error FROM review_actions WHERE proposal_id=? AND principal_id=? ORDER BY created_at DESC LIMIT 20`, string(query.ProposalID), string(endpoint.PrincipalID))
	if err != nil {
		return reply, err
	}
	defer rows.Close()
	for rows.Next() {
		var action seam.ReviewActionReceipt
		var raw string
		if err := rows.Scan(&action.TaskID, &action.CommandID, &action.ProposalID, &action.Action, &action.State, &raw, &action.Error); err != nil {
			return reply, err
		}
		if action.Action == "request_changes" {
			resource, err := readFeedbackResourceReadTx(ctx, tx, action.TaskID)
			if err != nil {
				return reply, err
			}
			observed, err := h.feedback.observeExecutionTx(ctx, tx, resource)
			if err != nil {
				return reply, err
			}
			action.Feedback = &observed
			reply.Actions = append(reply.Actions, action)
			continue
		}
		if reply.Proposal.Origin != nil && reply.Proposal.Origin.Kind == "run_review_set" {
			var receipt RunEffectReceipt
			if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
				return reply, err
			}
			action.RepositoryResults = receipt.project()
			reply.Actions = append(reply.Actions, action)
			continue
		}
		var landing LandingReceipt
		if err := json.Unmarshal([]byte(raw), &landing); err != nil {
			return reply, err
		}
		action.Commit = landing.Commit
		reply.Actions = append(reply.Actions, action)
	}
	return reply, rows.Err()
}
