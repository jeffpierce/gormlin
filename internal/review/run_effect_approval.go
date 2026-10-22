package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) admitRunApproval(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, raw []byte, requestDigest string, proposal Proposal) (seam.ReviewActionReceipt, error) {
	receipt := newRunEffects(proposal)
	var prior string
	err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('approve','reconcile','repair_index') ORDER BY created_at DESC,task_id DESC LIMIT 1`, proposal.ID).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return seam.ReviewActionReceipt{}, err
	}
	_ = tx.Rollback()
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
	tx, err = h.ledger.BeginWrite(ctx)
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
	if _, err := h.reviewTargetTx(ctx, tx, endpoint, command, true); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if prior != "" {
		var current string
		if err := tx.QueryRow(ctx, `SELECT receipt_json FROM review_actions WHERE proposal_id=? AND action IN('approve','reconcile','repair_index') ORDER BY created_at DESC,task_id DESC LIMIT 1`, proposal.ID).Scan(&current); err != nil {
			return seam.ReviewActionReceipt{}, err
		}
		if current != prior {
			return seam.ReviewActionReceipt{}, errors.New("review: repository effect receipts changed during approval recovery")
		}
	}
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: "approve", State: "queued", RepositoryResults: receipt.project()}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,'approve',?,'queued',?,?,?)`,
		reply.TaskID, command.CommandID, endpoint.PrincipalID, proposal.ID, requestDigest, string(raw), string(encoded), now, now)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE review_proposals SET state='approved',revision=revision+1 WHERE proposal_id=?`, proposal.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		h.notify()
	}
	return reply, err
}

func replayRunAction(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, requestDigest string) (seam.ReviewActionReceipt, bool, error) {
	reply := seam.ReviewActionReceipt{CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action}
	var saved, raw string
	err := tx.QueryRow(ctx, `SELECT request_digest,task_id,state,error,receipt_json FROM review_actions WHERE principal_id=? AND command_id=?`, endpoint.PrincipalID, command.CommandID).Scan(&saved, &reply.TaskID, &reply.State, &reply.Error, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return reply, false, nil
	}
	if err != nil {
		return reply, false, err
	}
	if saved != requestDigest {
		return reply, true, errors.New("review: changed same-command replay")
	}
	var receipt RunEffectReceipt
	if err := json.Unmarshal([]byte(raw), &receipt); err != nil {
		return reply, true, err
	}
	reply.RepositoryResults = receipt.project()
	return reply, true, nil
}
