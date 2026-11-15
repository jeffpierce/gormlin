package review

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxRejectReasonBytes = 4096

// RejectedProposalHook runs after a proposal has durably ended as rejected.
// It is the one place a rejected changeset's leftovers are released. A DAG
// worker's isolated worktree is removed here (git worktree remove, branch
// kept); the hook is installed by the host composition.
type RejectedProposalHook func(ctx context.Context, proposal Proposal) error

// SetRejectedProposalHook installs the hook once at composition. A second
// install is refused so two owners cannot both release the same leftovers.
func (s *Store) SetRejectedProposalHook(hook RejectedProposalHook) error {
	if s == nil || hook == nil {
		return errors.New("review: rejected-proposal hook needs a store and a function")
	}
	if s.rejectedHook != nil {
		return errors.New("review: rejected-proposal hook is already installed")
	}
	s.rejectedHook = hook
	return nil
}

// reject ends a proposed changeset as "rejected" with an optional operator
// reason. It is an operator command (the review bridge route); the worker
// review tool only publishes. The decision is durable before the hook runs, so
// a hook failure is reported on the receipt and never undoes the rejection.
func (h *Host) reject(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (seam.ReviewActionReceipt, error) {
	if command.CommandID == "" || command.ProposalID == "" || command.Revision < 1 || command.Digest == "" ||
		command.Feedback != "" || command.Path != "" || command.LocationID != "" ||
		!utf8.ValidString(command.Reason) || len(command.Reason) > maxRejectReasonBytes {
		return seam.ReviewActionReceipt{}, errors.New("review: invalid reject command")
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return seam.ReviewActionReceipt{}, err
	}
	task := seam.NewOpaqueID()
	var replay seam.ReviewActionReceipt
	var replayed bool
	var rejected Proposal
	err = h.book.admit(func() error {
		var e error
		if replay, replayed, e = h.book.replayLocked(endpoint, command); replayed || e != nil {
			return e
		}
		row, _, e := h.reviewTargetLocked(endpoint, command, false)
		if e != nil {
			return e
		}
		if h.book.countActions(string(row.Proposal.ID), activeEffectStates...) != 0 {
			return errors.New("review: an admitted effect is still active for this proposal")
		}
		if _, e = h.book.addAction(actionRow{Task: string(task), Command: string(command.CommandID), Principal: string(endpoint.PrincipalID),
			ProposalID: string(command.ProposalID), Action: string(command.Action), Request: string(raw), State: "rejected"}); e != nil {
			return e
		}
		h.book.move(row, "rejected")
		rejected = row.Proposal
		return nil
	})
	if replayed || err != nil {
		if err != nil {
			h.log.InfoContext(ctx, "review reject refused", "module", "review", "receipt", true, "command_id", command.CommandID, "proposal_id", command.ProposalID, "cause", err.Error())
		}
		return replay, err
	}
	h.log.InfoContext(ctx, "review proposal rejected", "module", "review", "task_id", task, "command_id", command.CommandID, "proposal_id", rejected.ID,
		"run_id", rejected.RunID, "attempt_id", rejected.AttemptID, "revision", rejected.Revision, "reason_bytes", len(command.Reason))
	receipt := seam.ReviewActionReceipt{TaskID: task, CommandID: command.CommandID, ProposalID: command.ProposalID, Action: command.Action, State: "rejected"}
	if h.rejectedHook == nil {
		h.log.InfoContext(ctx, "review rejected proposal has no release hook installed", "module", "review", "proposal_id", rejected.ID)
		return receipt, nil
	}
	if hookErr := h.rejectedHook(ctx, rejected); hookErr != nil {
		receipt.Error = hookErr.Error()
		h.log.WarnContext(ctx, "review rejected-proposal release failed", "module", "review", "proposal_id", rejected.ID, "cause", hookErr.Error(), "effect", "proposal rejected but its worktree/release step did not run")
		_ = h.book.with(func() error {
			if a := h.book.actionByCommand(string(endpoint.PrincipalID), string(command.CommandID)); a != nil {
				h.book.setAction(a, "rejected", "", hookErr.Error())
			}
			return nil
		})
		return receipt, nil
	}
	h.log.InfoContext(ctx, "review rejected-proposal release done", "module", "review", "proposal_id", rejected.ID)
	return receipt, nil
}
