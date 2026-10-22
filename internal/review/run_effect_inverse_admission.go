package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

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
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	defer tx.Rollback()
	if err := h.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if replay, found, err := replayRunAction(ctx, tx, endpoint, command, digest(raw)); found || err != nil {
		return replay, err
	}
	var state string
	var revision, active int64
	if err := tx.QueryRow(ctx, `SELECT state,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, proposal.ID, endpoint.PrincipalID).Scan(&state, &revision); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if state != proposal.State || revision != command.Revision {
		return seam.ReviewActionReceipt{}, errors.New("review: whole-run inverse target changed during capture")
	}
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM review_actions WHERE proposal_id=? AND action!='request_changes' AND state IN('queued','running','ref_pending','reconciling','repairing_index','repairing_revert')`, proposal.ID).Scan(&active); err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if active != 0 {
		return seam.ReviewActionReceipt{}, errors.New("review: another whole-run effect is still active")
	}
	reply := seam.ReviewActionReceipt{TaskID: seam.NewOpaqueID(), CommandID: command.CommandID, ProposalID: proposal.ID, Action: "revert", State: "queued", RepositoryResults: receipt.project()}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,receipt_json,created_at,updated_at) VALUES(?,?,?,?,?,'revert',?,'queued',?,?,?)`,
		reply.TaskID, command.CommandID, endpoint.PrincipalID, proposal.ID, digest(raw), string(raw), string(encoded), now, now)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE review_proposals SET state='revert_queued',revision=revision+1 WHERE proposal_id=?`, proposal.ID)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err == nil {
		h.notify()
	}
	return reply, err
}
