package dag

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func holdTyped(err error) *seam.TypedError {
	var t seam.TypedError
	if errors.As(err, &t) {
		return &t
	}
	return &seam.TypedError{Code: seam.CodeDAGInvalid, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: "The hold command was refused.", UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "hold_refused"}}
}
func holdReply(s seam.DAGHoldSnapshot) seam.DAGHoldWaitReply {
	return seam.DAGHoldWaitReply{SchemaVersion: seam.DAGHoldWaitReplySchema, HoldID: s.HoldID, HoldGeneration: s.Generation, RunID: s.RunID, TaskID: s.TaskID, AttemptID: s.AttemptID, Ruling: *s.Ruling, Proposal: s.Proposal}
}

// ReceiveHoldRuling hands a recorded ruling to the waiting worker once.
func (s *Store) ReceiveHoldRuling(ctx context.Context, id seam.DAGWorkerIdentity, holdID seam.OpaqueID, generation int64) (seam.DAGHoldWaitReply, bool, error) {
	if !validHoldID(holdID) || id.OperationID == "" || id.ToolCallID == "" || generation <= 0 {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_receive_shape", "The hold receive identity is invalid.")
	}
	snap, err := s.ReadWorkerHold(ctx, id, holdID)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	if snap.State == holdReleased && snap.Ruling != nil {
		return holdReply(snap), true, nil
	}
	if snap.State != holdRuled {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	if generation != snap.Generation {
		// The worker read an older generation of its own hold; the ruling is for the hold, not a counter.
		s.log.Info("worker hold receive resolved current generation", "module", "dag", "hold_id", holdID, "expected_generation", generation, "current_generation", snap.Generation)
		generation = snap.Generation
	}
	if !workerWaiting(s, id.OperationID, id.ToolCallID) {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	released := false
	received := now()
	err = s.mutate(snap.RunID, func(r *runDoc) error {
		h := r.hold(holdID)
		t := r.task(snap.TaskID)
		cur := r.currentAttempt(t)
		if h == nil || !holdActorMatches(r, h, id) || h.State != holdRuled || h.Generation != generation || cur == nil || cur.ID != snap.AttemptID || terminalAttempt(cur.State) {
			return nil
		}
		h.Ruling.ReceivedAt = received
		h.State, h.UpdatedAt = holdReleased, received
		h.Generation++
		r.touch()
		r.appendLog("worker_hold_released", string(snap.TaskID), string(snap.AttemptID), "ruling_consumed", "")
		released = true
		return nil
	})
	if err != nil || !released {
		return seam.DAGHoldWaitReply{}, false, err
	}
	snap, err = s.ReadWorkerHold(ctx, id, holdID)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	s.log.Info("worker hold ruling consumed", "module", "dag", "run_id", snap.RunID, "hold_id", holdID, "generation", snap.Generation)
	return holdReply(snap), true, nil
}

// RuleHold records the project lead's ruling on an open hold, or cancels its attempt.
// A refusal is a returned mutation with Applied=false and the cause.
func (s *Store) RuleHold(ctx context.Context, cmd seam.DAGHoldRulingCommand) (seam.DAGHoldMutation, error) {
	return s.ruleHold(ctx, cmd, rulerOperator)
}

// currentHold is the task's current hold: the newest hold of its current
// attempt. A hold id or attempt id the caller names is only a hint; when it
// is not the current one the ruling lands on the current one (and is logged).
func currentHold(r *runDoc, t *taskDoc, cmd seam.DAGHoldRulingCommand) *holdDoc {
	if cmd.HoldID != "" {
		if h := r.hold(cmd.HoldID); h != nil && h.TaskID == t.ID && h.AttemptID == t.Current {
			return h
		}
	}
	var best *holdDoc
	for _, h := range r.Holds {
		if h.TaskID == t.ID && h.AttemptID == t.Current && (best == nil || h.Sequence > best.Sequence) {
			best = h
		}
	}
	return best
}

// ruleHold is RuleHold for a named ruler: the operator, or an agent that may rule on the
// run (RuleHoldAsAgent). The ruler is recorded in the run log beside the ruling. It rules on
// the task's current hold with no hold generation or attempt id to match; a repeat, or a
// ruling on an attempt that is over or already cancelling, is a no-op with a disposition.
func (s *Store) ruleHold(ctx context.Context, cmd seam.DAGHoldRulingCommand, by string) (seam.DAGHoldMutation, error) {
	if len(cmd.Reply) > maxRulingReason {
		cmd.Reply = s.boundRulingText(cmd.RunID, cmd.TaskID, "rule_hold", cmd.Reply)
	}
	if err := validateHoldCommand(cmd); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	m := seam.DAGHoldMutation{SchemaVersion: seam.DAGHoldMutationSchema, CommandID: cmd.CommandID, TraceID: cmd.TraceID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID}
	notWaiting := false
	err := s.mutateRun(cmd.RunID, true, func(r *runDoc) error {
		if cmd.Endpoint.PrincipalID != "" {
			if err := qualifyRunPrincipal(r.Principal, cmd.Endpoint.PrincipalID); err != nil {
				return err
			}
		}
		m.Revision = r.Revision
		t := r.task(cmd.TaskID)
		if t == nil {
			return s.refuse(&m, invalid("task_missing", "The DAG task does not exist."))
		}
		h := currentHold(r, t, cmd)
		if h == nil {
			return s.refuse(&m, invalid("hold_missing", "That task has no worker hold to rule on."))
		}
		if (cmd.HoldID != "" && cmd.HoldID != h.ID) || (cmd.ExpectedAttemptID != "" && cmd.ExpectedAttemptID != t.Current) {
			s.log.Info("DAG control resolved current attempt", "module", "dag", "run_id", cmd.RunID, "task_id", cmd.TaskID, "action", cmd.Action, "command_id", cmd.CommandID,
				"expected_attempt_id", cmd.ExpectedAttemptID, "current_attempt_id", t.Current, "expected_hold_id", cmd.HoldID, "current_hold_id", h.ID, "effect", "ruled on the current hold")
		}
		snap := s.holdSnapshot(r, h)
		m.HoldID, m.AttemptID, m.HoldGeneration = snap.HoldID, snap.AttemptID, snap.Generation
		cur := r.currentAttempt(t)
		switch {
		case cur == nil || terminalAttempt(cur.State):
			m.Disposition = "already_terminal"
			return errNoChange
		case cur.CancelRequested || snap.State == holdCancel:
			m.Disposition = "already_cancelling"
			return errNoChange
		case snap.State == holdWithdrawn:
			m.Disposition = holdWithdrawn
			return errNoChange
		case cmd.Action != "cancel" && snap.State != holdOpen:
			m.Disposition = "already_ruled"
			return errNoChange
		case cmd.Action == "approve_proposal" && (snap.Proposal == nil || snap.Proposal.ProposalID != cmd.ProposalID):
			return s.refuse(&m, invalid("proposal_mismatch", "The approval does not name the stored proposal."))
		}
		at := now()
		if cmd.Action == "cancel" {
			for _, res := range cur.Results {
				if terminalAttempt(res.Outcome) && !res.Open {
					m.Disposition = "already_terminal"
					return errNoChange
				}
			}
			cur.CancelRequested = true
			r.Cancels = append(r.Cancels, &cancelDoc{CommandID: cmd.CommandID, TaskID: snap.TaskID, AttemptID: snap.AttemptID, WorkOriginID: snap.WorkOriginID, CreatedAt: at})
			h.State, h.UpdatedAt = holdCancel, at
			h.Generation++
			m.Applied, m.Disposition, m.HoldGeneration = true, holdCancel, h.Generation
			r.touch()
			m.Revision = r.Revision
			r.appendLog("worker_hold_cancel_requested", string(snap.TaskID), string(snap.AttemptID), "operator_cancel", "")
			return nil
		}
		reply := cmd.Reply
		if cmd.Action == "approve_proposal" {
			reply = snap.Proposal.Resolution
		}
		notWaiting = !workerWaiting(s, snap.OperationID, snap.ToolCallID)
		m.RulingID = seam.NewOpaqueID()
		h.Ruling = &rulingDoc{ID: m.RulingID, ReceiptID: m.ReceiptID, CommandID: cmd.CommandID, Action: string(cmd.Action), Reply: reply, ProposalID: cmd.ProposalID, CreatedAt: at}
		h.State, h.UpdatedAt = holdRuled, at
		h.Generation++
		m.Applied, m.Disposition, m.HoldGeneration = true, "ruling_recorded", h.Generation
		r.touch()
		m.Revision = r.Revision
		r.appendLog("worker_hold_ruled", string(snap.TaskID), string(snap.AttemptID), "ruling_recorded; ruled by "+rulerLabel(by), "")
		return nil
	}, nil)
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if m.Error != nil {
		s.log.Info("worker hold command refused", "module", "dag", "run_id", m.RunID, "hold_id", m.HoldID, "cause", diagnosticCause(m.Error))
	}
	if notWaiting && m.Applied {
		s.log.Info("worker hold ruling recorded with no worker waiting", "module", "dag", "run_id", m.RunID, "hold_id", m.HoldID, "attempt_id", m.AttemptID,
			"effect", "the ruling is saved; the worker reads it if it is still or again waiting")
	}
	s.log.Info("worker hold command", "module", "dag", "receipt", true, "command_id", cmd.CommandID, "receipt_id", m.ReceiptID, "run_id", cmd.RunID, "hold_id", m.HoldID, "action", cmd.Action, "applied", m.Applied, "disposition", m.Disposition, "ruled_by", by)
	return m, nil
}

// refuse records the cause on m. It returns errNoChange so the run is not rewritten.
func (s *Store) refuse(m *seam.DAGHoldMutation, cause error) error {
	m.Applied, m.Disposition, m.Error = false, "refused", holdTyped(cause)
	return errNoChange
}

func validateHoldCommand(c seam.DAGHoldRulingCommand) error {
	if !validHoldID(c.CommandID) || !validHoldID(c.TraceID) || !validHoldID(c.RunID) || !validHoldID(c.TaskID) {
		return invalid("hold_command_shape", "The hold ruling command is incomplete.")
	}
	switch c.Action {
	case "reply":
		if !validHoldText(c.Reply, seam.LiveControlMaxTextBytes, true) || c.ProposalID != "" {
			return invalid("hold_reply_shape", "The reply ruling is invalid.")
		}
	case "approve_proposal":
		if !validHoldID(c.ProposalID) || c.Reply != "" {
			return invalid("hold_approval_shape", "The approval ruling is invalid.")
		}
	case "cancel":
		if c.Reply != "" || c.ProposalID != "" {
			return invalid("hold_cancel_shape", "The cancellation ruling is invalid.")
		}
	default:
		return invalid("hold_action", "The hold action is invalid.")
	}
	return nil
}
