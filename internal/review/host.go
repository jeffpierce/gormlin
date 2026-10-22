package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Host owns durable landing tasks and the window-lifetime executor. Accepted
// decisions survive page deadlines; shutdown cancels work and waits for exit.
type Host struct {
	*Store
	ctx        context.Context
	cancel     context.CancelFunc
	wake       chan struct{}
	editor     EditorReader
	feedback   *FeedbackAuthority
	done       sync.WaitGroup
	recoveryMu sync.Mutex
	coAuthors  func() []string
}

func NewHost(ctx context.Context, store *Store, editor EditorReader, feedback ...*FeedbackAuthority) (*Host, error) {
	var authority *FeedbackAuthority
	if len(feedback) > 0 {
		authority = feedback[0]
	}
	return NewHostWithCoAuthors(ctx, store, editor, authority, nil)
}

func NewHostWithCoAuthors(ctx context.Context, store *Store, editor EditorReader, feedback *FeedbackAuthority, coAuthors func() []string) (*Host, error) {
	lifetime, cancel := context.WithCancel(ctx)
	h := &Host{Store: store, ctx: lifetime, cancel: cancel, wake: make(chan struct{}, 1), editor: editor, feedback: feedback, coAuthors: coAuthors}
	tx, err := store.ledger.BeginWrite(ctx)
	if err != nil {
		cancel()
		return nil, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `UPDATE review_proposals SET state=CASE WHEN state IN('reverting','revert_uncertain') THEN 'revert_uncertain' ELSE 'uncertain' END,revision=revision+1 WHERE proposal_id IN (SELECT proposal_id FROM review_actions WHERE state IN ('running','ref_pending','repairing_revert'))`)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE review_actions SET state='uncertain',error='Host stopped before the effect outcome was retained; inspect its exact receipt before another effect.' WHERE state IN ('running','ref_pending','launching','reconciling','repairing_index','repairing_revert')`)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	h.done.Add(1)
	go h.run()
	h.notify()
	return h, nil
}
func (h *Host) Close() {
	if h != nil {
		h.cancel()
		h.done.Wait()
	}
}
func (h *Host) notify() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *Host) Command(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	if command.Action == "request_changes" {
		if h.feedback == nil {
			return seam.ReviewActionReceipt{}, errors.New("review: request-changes authority unavailable")
		}
		return h.feedback.RequestChanges(ctx, endpoint, command)
	}
	if command.Action == "revert" {
		return h.admitRevert(ctx, endpoint, command)
	}
	if command.Action == "reconcile_revert" || command.Action == "repair_revert" {
		return h.reconcileRevert(ctx, endpoint, command)
	}
	if command.Action == "reconcile" || command.Action == "repair_index" {
		return h.reconcile(ctx, endpoint, command)
	}
	if command.Action == "open_editor" {
		return h.openEditor(ctx, endpoint, command)
	}
	if command.Action != "approve" || command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" || command.Feedback != "" || command.Path != "" || command.LocationID != "" {
		return seam.ReviewActionReceipt{}, errors.New("review: invalid approval command")
	}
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
	var savedDigest, taskID, state string
	err = tx.QueryRow(ctx, `SELECT request_digest,task_id,state FROM review_actions WHERE principal_id=? AND command_id=?`, string(endpoint.PrincipalID), string(command.CommandID)).Scan(&savedDigest, &taskID, &state)
	if err == nil {
		if savedDigest != requestDigest {
			return seam.ReviewActionReceipt{}, errors.New("review: changed same-command replay")
		}
		replay, _, err := replayRunAction(ctx, tx, endpoint, command, requestDigest)
		return replay, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.ReviewActionReceipt{}, err
	}
	proposal, err := h.reviewTargetTx(ctx, tx, endpoint, command, true)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	if proposal.RunSet != nil {
		return h.admitRunApproval(ctx, tx, endpoint, command, raw, requestDigest, proposal)
	}
	task := seam.NewOpaqueID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO review_actions(task_id,command_id,principal_id,proposal_id,request_digest,action,request_json,state,created_at,updated_at) VALUES(?,?,?,?,?,?,?,'queued',?,?)`, string(task), string(command.CommandID), string(endpoint.PrincipalID), string(command.ProposalID), requestDigest, command.Action, string(raw), now, now)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE review_proposals SET state='approved',revision=revision+1 WHERE proposal_id=?`, string(command.ProposalID))
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	h.log.InfoContext(ctx, "review approval admitted", "module", "review", "task_id", task, "command_id", command.CommandID, "proposal_id", command.ProposalID, "digest", command.Digest)
	h.notify()
	return seam.ReviewActionReceipt{TaskID: task, CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action, State: "queued"}, nil
}

func (h *Host) run() {
	defer h.done.Done()
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-h.wake:
		}
		for h.ctx.Err() == nil {
			task, action, proposal, found, err := h.claim()
			if err != nil {
				h.log.Error("review task claim failed", "module", "review", "cause", err.Error())
				select {
				case <-h.ctx.Done():
					return
				case <-time.After(2 * time.Second):
					h.notify()
				}
				break
			}
			if !found {
				break
			}
			if action == "revert" {
				h.executeRevert(task, proposal)
			} else {
				h.execute(task, proposal)
			}
		}
	}
}
func (h *Host) claim() (string, string, Proposal, bool, error) {
	tx, err := h.ledger.BeginWrite(h.ctx)
	if err != nil {
		return "", "", Proposal{}, false, err
	}
	defer tx.Rollback()
	var task, action, raw string
	err = tx.QueryRow(h.ctx, `SELECT a.task_id,a.action,p.snapshot_json FROM review_actions a JOIN review_proposals p ON p.proposal_id=a.proposal_id WHERE a.state='queued' AND a.action IN('approve','revert') ORDER BY a.created_at LIMIT 1`).Scan(&task, &action, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", Proposal{}, false, nil
	}
	if err != nil {
		return "", "", Proposal{}, false, err
	}
	proposal, err := decodeProposal(raw)
	if err != nil {
		return "", "", Proposal{}, false, err
	}
	_, err = tx.Exec(h.ctx, `UPDATE review_actions SET state='running',updated_at=? WHERE task_id=?`, time.Now().UTC().Format(time.RFC3339Nano), task)
	if err == nil {
		next := "landing"
		if action == "revert" {
			next = "reverting"
		}
		_, err = tx.Exec(h.ctx, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=?`, next, string(proposal.ID))
	}
	if err == nil {
		err = tx.Commit()
	}
	return task, action, proposal, err == nil, err
}
func (h *Host) execute(task string, proposal Proposal) {
	if proposal.RunSet != nil {
		h.executeRunLanding(task, proposal)
		return
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(h.ctx, 2*time.Minute)
	defer cancel()
	coAuthors := h.currentCoAuthors()
	h.logLandingAttribution(task, proposal, coAuthors)
	receipt, landingErr := LandWithCoAuthors(ctx, proposal, coAuthors, func(receipt LandingReceipt) error {
		return h.saveReceipt(ctx, task, receipt)
	})
	state, proposalState, cause := "completed", "landed", ""
	if landingErr != nil {
		state, proposalState, cause = "failed", "failed", landingErr.Error()
		if receipt.Commit != "" {
			state, proposalState = "uncertain", "uncertain"
		}
	}
	// Retain the result even if window shutdown cancelled the Git operation.
	settle, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	raw, _ := json.Marshal(receipt)
	tx, err := h.ledger.BeginWrite(settle)
	if err == nil {
		defer tx.Rollback()
		_, err = tx.Exec(settle, `UPDATE review_actions SET state=?,receipt_json=?,error=?,updated_at=? WHERE task_id=?`, state, string(raw), cause, time.Now().UTC().Format(time.RFC3339Nano), task)
		if err == nil {
			_, err = tx.Exec(settle, `UPDATE review_proposals SET state=?,revision=revision+1 WHERE proposal_id=?`, proposalState, string(proposal.ID))
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	h.log.Info("review landing outcome", "module", "review", "task_id", task, "proposal_id", proposal.ID, "commit", receipt.Commit, "index_applied", receipt.IndexApplied, "state", state, "cause", cause, "receipt_error", err, "duration_ms", time.Since(started).Milliseconds())
}
func (h *Host) saveReceipt(ctx context.Context, task string, receipt LandingReceipt) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	tx, err := h.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var qualified int
	err = tx.QueryRow(ctx, `SELECT COUNT(*) FROM review_actions a JOIN review_proposals p ON p.proposal_id=a.proposal_id JOIN dag_tasks t ON t.task_id=p.task_id AND t.run_id=p.run_id WHERE a.task_id=? AND a.state='running' AND p.state='landing' AND t.current_attempt_id=p.attempt_id`, task).Scan(&qualified)
	if err != nil {
		return err
	}
	if qualified != 1 {
		return errors.New("review: approved attempt changed before landing effect")
	}
	result, err := tx.Exec(ctx, `UPDATE review_actions SET state='ref_pending',receipt_json=?,updated_at=? WHERE task_id=? AND state='running'`, string(raw), time.Now().UTC().Format(time.RFC3339Nano), task)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("review: landing receipt lost its exact running task")
	}
	return tx.Commit()
}
