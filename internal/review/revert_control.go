package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) admitRevert(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	if command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" || command.Feedback != "" || command.Path != "" {
		return reply, errors.New("review: invalid revert command")
	}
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
			return reply, errors.New("review: changed revert command replay")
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
		proposal.State, proposal.Revision = state, revision
		_ = tx.Rollback()
		return h.admitRunRevert(ctx, endpoint, command, proposal)
	}
	if state != "landed" || revision != command.Revision || proposal.reviewDigest() != command.Digest {
		return reply, errors.New("review: revert requires the exact current landed proposal")
	}
	if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action='approve' ORDER BY created_at DESC LIMIT 1`, string(command.ProposalID)).Scan(&receiptJSON); err != nil {
		return reply, err
	}
	var landed LandingReceipt
	if err := json.Unmarshal([]byte(receiptJSON), &landed); err != nil {
		return reply, err
	}
	_ = tx.Rollback()
	inverse, err := CaptureInverse(ctx, proposal, landed)
	if err != nil {
		return reply, err
	}
	receipt := RevertReceipt{Snapshot: inverse, OriginalCommit: landed.Commit, LandingReceipt: LandingReceipt{Ref: landed.Ref}}
	receiptRaw, err := json.Marshal(receipt)
	if err != nil {
		return reply, err
	}
	tx, err = h.ledger.BeginWrite(ctx)
	if err != nil {
		return reply, err
	}
	defer tx.Rollback()
	if err := h.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return reply, err
	}
	// Recheck replay after the filesystem read: two identical callers may have
	// reached capture, but only one command may become queued work.
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state,error FROM review_actions WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&saved, &reply.TaskID, &reply.State, &reply.Error)
	if err == nil {
		if saved != requestDigest {
			return reply, errors.New("review: changed revert command replay")
		}
		return reply, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return reply, err
	}
	result, err := tx.Exec(ctx, `UPDATE review_proposals SET state='revert_queued',revision=revision+1 WHERE proposal_id=? AND principal_id=? AND state='landed' AND revision=?`, string(command.ProposalID), string(endpoint.PrincipalID), command.Revision)
	if err != nil {
		return reply, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return reply, errors.New("review: landed proposal changed during inverse capture")
	}
	reply.TaskID, reply.State = seam.NewOpaqueID(), "queued"
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?, 'revert',?,'queued',?,?,?)`, string(reply.TaskID), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, string(raw), string(receiptRaw), now, now)
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		h.log.InfoContext(ctx, "review revert admitted", "module", "review", "proposal_id", proposal.ID, "task_id", reply.TaskID, "original_commit", landed.Commit, "inverse_base", inverse.BaseCommit, "inverse_digest", inverse.Digest)
		h.notify()
	}
	return reply, err
}
