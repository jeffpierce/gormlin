package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) inspectRecovery(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.ReviewQuery) (seam.ReviewReply, error) {
	proposal, err := h.Store.Read(ctx, endpoint, query.ProposalID)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	if proposal.RunSet != nil {
		return h.inspectRunRecovery(ctx, proposal, false)
	}
	tx, err := h.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	defer tx.Close()
	if err := h.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		return seam.ReviewReply{}, err
	}
	var raw string
	err = tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND principal_id=? AND action='approve' ORDER BY created_at DESC LIMIT 1`, string(query.ProposalID), string(endpoint.PrincipalID)).Scan(&raw)
	if err != nil {
		return seam.ReviewReply{}, err
	}
	var receipt LandingReceipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return seam.ReviewReply{}, err
	}
	observation, err := ObserveLanding(ctx, proposal, receipt)
	view := project(proposal)
	return seam.ReviewReply{Proposal: &view, Recovery: &observation}, err
}

func (h *Host) reconcile(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	if command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" || command.Path != "" || command.Feedback != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: invalid recovery command")
	}
	// One explicit recovery effect at a time in this host. The ledger's active
	// action check also survives callers and rejects overlapping distinct IDs.
	h.recoveryMu.Lock()
	defer h.recoveryMu.Unlock()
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
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	var saved string
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state,error FROM review_actions WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&saved, &reply.TaskID, &reply.State, &reply.Error)
	if err == nil {
		if saved != requestDigest {
			return reply, errors.New("review: changed recovery command replay")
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
		return h.reconcileRunEffects(ctx, endpoint, command, proposal, false)
	}
	if revision != command.Revision || proposal.reviewDigest() != command.Digest || (state != "uncertain" && state != "failed") {
		return reply, errors.New("review: recovery target changed or no longer needs recovery")
	}
	var active int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM review_actions WHERE proposal_id=? AND state IN('reconciling','repairing_index')`, string(command.ProposalID)).Scan(&active); err != nil {
		return reply, err
	}
	if active != 0 {
		return reply, errors.New("review: another recovery action is still active")
	}
	if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND principal_id=? AND action='approve' ORDER BY created_at DESC LIMIT 1`, string(command.ProposalID), string(endpoint.PrincipalID)).Scan(&receiptJSON); err != nil {
		return reply, err
	}
	var receipt LandingReceipt
	if err := json.Unmarshal([]byte(receiptJSON), &receipt); err != nil {
		return reply, err
	}
	reply.TaskID, reply.State = seam.NewOpaqueID(), "reconciling"
	if command.Action == "repair_index" {
		reply.State = "repairing_index"
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?)`, string(reply.TaskID), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, command.Action, string(raw), reply.State, now, now)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return reply, err
	}
	observation, effectErr := ObserveLanding(ctx, proposal, receipt)
	if effectErr == nil && command.Action == "repair_index" {
		observation, effectErr = RepairLandingIndex(ctx, proposal, receipt)
	}
	next := "uncertain"
	reply.State = "reconciled"
	if effectErr != nil {
		reply.State, reply.Error = "uncertain", effectErr.Error()
	} else {
		switch observation.State {
		case "landed":
			next = "landed"
		case "not_applied":
			next = "proposed"
		default:
			reply.State, reply.Error = "uncertain", observation.Reason
		}
	}
	reply.Commit = receipt.Commit
	settle, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx, err = h.ledger.BeginWrite(settle)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	result, _ := json.Marshal(observation)
	_, err = tx.Exec(settle, `UPDATE review_actions SET state=?,receipt_json=?,error=?,updated_at=? WHERE task_id=?`, reply.State, string(result), reply.Error, time.Now().UTC().Format(time.RFC3339Nano), string(reply.TaskID))
	if err == nil {
		result, updateErr := tx.Exec(settle, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=? AND revision=?`, next, string(command.ProposalID), command.Revision)
		err = updateErr
		if err == nil {
			if n, e := result.RowsAffected(); e != nil || n != 1 {
				err = errors.New("review: proposal changed during landing recovery")
			}
		}
	}
	if err == nil {
		err = tx.Commit()
	}
	h.log.InfoContext(settle, "review landing reconciled", "module", "review", "task_id", reply.TaskID, "proposal_id", proposal.ID, "action", command.Action, "observation", observation.State, "state", next, "commit", receipt.Commit, "cause", reply.Error, "receipt_error", err)
	return reply, err
}
