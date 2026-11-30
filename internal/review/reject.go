package review

import (
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxRejectReasonBytes = 4096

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
	return receipt, nil
}
