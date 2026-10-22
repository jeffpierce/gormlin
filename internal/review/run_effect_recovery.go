package review

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) reconcileRunEffects(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, proposal Proposal, reverting bool) (seam.ReviewActionReceipt, error) {
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	requestDigest := digest(raw)
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	defer tx.Rollback()
	if err := h.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if replay, found, err := replayRunAction(ctx, tx, endpoint, command, requestDigest); found || err != nil {
		return replay, err
	}
	var revision int64
	var state, prior string
	if err := tx.QueryRow(ctx, `SELECT state,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, proposal.ID, endpoint.PrincipalID).Scan(&state, &revision); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	allowed := state == "failed" || state == "uncertain" || state == "partially_landed"
	if reverting {
		allowed = state == "revert_uncertain" || state == "partially_reverted"
	}
	if !allowed || revision != command.Revision || proposal.reviewDigest() != command.Digest || command.LocationID != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: whole-run recovery target changed")
	}
	var active int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM review_actions WHERE proposal_id=? AND action!='request_changes' AND state IN('queued','running','ref_pending','reconciling','repairing_index','repairing_revert')`, proposal.ID).Scan(&active); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if active != 0 {
		return seam.ReviewActionReceipt{}, errors.New("review: an exact whole-run action is still active")
	}
	selectReceipt := `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('approve','reconcile','repair_index') ORDER BY created_at DESC,task_id DESC LIMIT 1`
	if reverting {
		selectReceipt = `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('revert','reconcile_revert','repair_revert') ORDER BY created_at DESC,task_id DESC LIMIT 1`
	}
	if err := tx.QueryRow(ctx, selectReceipt, proposal.ID).Scan(&prior); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	receipt, err := decodeRunEffects(prior, proposal)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: command.Action, State: "reconciling"}
	if command.Action == "repair_index" {
		reply.State = "repairing_index"
	}
	if reverting {
		reply.State = "repairing_revert"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		reply.TaskID, command.CommandID, endpoint.PrincipalID, proposal.ID, requestDigest, command.Action, string(raw), reply.State, prior, now, now)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return reply, err
	}
	observation := observeRunEffects(ctx, proposal, &receipt, reverting, command.Action == "repair_index" || command.Action == "repair_revert")
	reply.RepositoryResults = observation.RepositoryResults
	reply.State, _ = runEffectState(receipt, reverting)
	return reply, h.settleRunEffects(string(reply.TaskID), proposal, receipt, reverting)
}
