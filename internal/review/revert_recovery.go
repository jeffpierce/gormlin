package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) latestRevert(ctx context.Context, endpoint seam.SurfaceEndpoint, proposalID seam.OpaqueID) (RevertReceipt, error) {
	var receipt RevertReceipt
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return receipt, err
	}
	defer tx.Close()
	if err := h.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		return receipt, err
	}
	var raw string
	err = tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND principal_id=? AND action='revert' ORDER BY created_at DESC LIMIT 1`, string(proposalID), string(endpoint.PrincipalID)).Scan(&raw)
	if err != nil {
		return receipt, err
	}
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return receipt, err
	}
	return receipt, receipt.Snapshot.Verify()
}

func (h *Host) inspectRevert(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
	proposal, err := h.Store.Read(ctx, endpoint, query.ProposalID)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	if proposal.RunSet != nil {
		return h.inspectRunRecovery(ctx, proposal, true)
	}
	receipt, err := h.latestRevert(ctx, endpoint, query.ProposalID)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	observation, err := ObserveRevert(ctx, proposal, receipt)
	view := project(proposal)
	return seam.ReviewReply{Proposal: &view, Recovery: &observation}, err
}

func (h *Host) reconcileRevert(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	if command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" || command.Feedback != "" || command.Path != "" {
		return reply, errors.New("review: invalid revert recovery command")
	}
	h.recoveryMu.Lock()
	defer h.recoveryMu.Unlock()
	raw, err := json.Marshal(command)
	if err != nil {
		return reply, err
	}
	requestDigest := digest(raw)
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	if err := h.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return reply, err
	}
	var saved string
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state,error FROM review_actions WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&saved, &reply.TaskID, &reply.State, &reply.Error)
	if err == nil {
		if saved != requestDigest {
			return reply, errors.New("review: changed revert recovery replay")
		}
		replay, _, err := replayRunAction(ctx, tx, endpoint, command, requestDigest)
		return replay, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply, err
	}
	var encoded, state, receiptJSON string
	var revision int64
	if err := tx.QueryRow(ctx, `SELECT snapshot_json,state,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(command.ProposalID), string(endpoint.PrincipalID)).Scan(&encoded, &state, &revision); err != nil {
		return reply, err
	}
	proposal, err := decodeProposal(encoded)
	if err != nil {
		return reply, err
	}
	if proposal.RunSet != nil {
		_ = tx.Rollback()
		return h.reconcileRunEffects(ctx, endpoint, command, proposal, true)
	}
	if state != "revert_uncertain" || revision != command.Revision || proposal.reviewDigest() != command.Digest {
		return reply, errors.New("review: revert recovery target changed")
	}
	var active int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM review_actions WHERE proposal_id=? AND state='repairing_revert'`, string(command.ProposalID)).Scan(&active); err != nil {
		return reply, err
	}
	if active != 0 {
		return reply, errors.New("review: a revert recovery is already active")
	}
	if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action='revert' ORDER BY created_at DESC LIMIT 1`, string(command.ProposalID)).Scan(&receiptJSON); err != nil {
		return reply, err
	}
	var receipt RevertReceipt
	if err := json.Unmarshal([]byte(receiptJSON), &receipt); err != nil {
		return reply, err
	}
	if err := receipt.Snapshot.Verify(); err != nil {
		return reply, err
	}
	reply.TaskID, reply.State = seam.NewOpaqueID(), "repairing_revert"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'repairing_revert',?,?)`, string(reply.TaskID), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, command.Action, string(raw), now, now)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return reply, err
	}
	observation, effectErr := ObserveRevert(ctx, proposal, receipt)
	if effectErr == nil && command.Action == "repair_revert" {
		observation, effectErr = FinishRevert(ctx, proposal, receipt)
	}
	next := "revert_uncertain"
	reply.State, reply.Commit = "reconciled", receipt.Commit
	if effectErr != nil {
		reply.State, reply.Error = "uncertain", effectErr.Error()
	} else {
		switch observation.State {
		case "not_applied":
			next = "landed"
		case "reverted":
			next = "reverted"
		default:
			reply.State, reply.Error = "uncertain", observation.Reason
		}
	}
	settle, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err = h.ledger.BeginWrite(settle)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	observed, _ := json.Marshal(observation)
	_, err = tx.Exec(settle, `UPDATE review_actions SET state=?,receipt_json=?,error=?,updated_at=? WHERE task_id=?`, reply.State, string(observed), reply.Error, time.Now().UTC().Format(time.RFC3339Nano), string(reply.TaskID))
	if err == nil {
		result, updateErr := tx.Exec(settle, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=? AND state='revert_uncertain' AND revision=?`, next, string(proposal.ID), command.Revision)
		err = updateErr
		if err == nil {
			if n, e := result.RowsAffected(); e != nil || n != 1 {
				err = errors.New("review: proposal changed during revert recovery")
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	h.log.InfoContext(settle, "review revert reconciled", "module", "review", "proposal_id", proposal.ID, "task_id", reply.TaskID, "state", next, "observation", observation.State, "commit", receipt.Commit, "cause", reply.Error, "receipt_error", err)
	return reply, err
}
