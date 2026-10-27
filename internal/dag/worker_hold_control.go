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
func (s *Store) ReceiveHoldRuling(_ context.Context, id seam.DAGWorkerIdentity, holdID seam.OpaqueID, generation int64) (seam.DAGHoldWaitReply, bool, error) {
	if !validHoldID(holdID) || id.OperationID == "" || id.ToolCallID == "" || generation <= 0 {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_receive_shape", "The hold receive identity is invalid.")
	}
	snap, err := s.readHold(holdID)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	var owned bool
	_ = s.readAll(func(all []*runDoc) error {
		for _, r := range all {
			if h := r.hold(holdID); h != nil {
				owned = holdActorMatches(h, id)
			}
		}
		return nil
	})
	if snap.OperationID != id.OperationID || snap.ToolCallID != id.ToolCallID || !owned {
		return seam.DAGHoldWaitReply{}, false, invalid("hold_actor", "The worker identity does not own this hold.")
	}
	if snap.State == holdReleased && snap.Ruling != nil {
		return holdReply(snap), true, nil
	}
	if snap.State != holdRuled {
		return seam.DAGHoldWaitReply{}, false, nil
	}
	if generation != snap.Generation {
		return seam.DAGHoldWaitReply{}, false, conflict("hold_generation_stale", "The hold generation changed; read it again.")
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
		if h == nil || h.State != holdRuled || h.Generation != generation || cur == nil || cur.ID != snap.AttemptID || terminalAttempt(cur.State) {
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
	snap, err = s.readHold(holdID)
	if err != nil {
		return seam.DAGHoldWaitReply{}, false, err
	}
	s.log.Info("worker hold ruling consumed", "module", "dag", "run_id", snap.RunID, "hold_id", holdID, "generation", snap.Generation)
	return holdReply(snap), true, nil
}

// RuleHold records Jeff's ruling on an open hold, or cancels its attempt.
// A refusal is a returned mutation with Applied=false and the cause.
func (s *Store) RuleHold(ctx context.Context, cmd seam.DAGHoldRulingCommand) (seam.DAGHoldMutation, error) {
	if err := validateHoldCommand(cmd); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	if err := s.conversations.ValidateEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return seam.DAGHoldMutation{}, err
	}
	m := seam.DAGHoldMutation{SchemaVersion: seam.DAGHoldMutationSchema, CommandID: cmd.CommandID, TraceID: cmd.TraceID, ReceiptID: seam.NewOpaqueID(), RunID: cmd.RunID, TaskID: cmd.TaskID, AttemptID: cmd.ExpectedAttemptID, HoldID: cmd.HoldID}
	err := s.mutate(cmd.RunID, func(r *runDoc) error {
		m.Revision = r.Revision
		if r.Principal != string(cmd.Endpoint.PrincipalID) {
			return invalid("principal_scope", "DAG hold principal does not match this run.")
		}
		h := r.hold(cmd.HoldID)
		if h == nil {
			return s.refuse(&m, invalid("hold_missing", "The worker hold is unavailable."))
		}
		snap := s.holdSnapshot(r, h)
		m.HoldGeneration = snap.Generation
		t := r.task(snap.TaskID)
		cur := r.currentAttempt(t)
		switch {
		case cur == nil || cur.ID != snap.AttemptID:
			return s.refuse(&m, conflict("attempt_stale", "The hold attempt is no longer current."))
		case terminalAttempt(cur.State):
			return s.refuse(&m, conflict("attempt_terminal", "The attempt is already terminal."))
		case cur.CancelRequested:
			return s.refuse(&m, conflict("attempt_cancel_requested", "The attempt is already cancelling."))
		case snap.RunID != cmd.RunID || snap.TaskID != cmd.TaskID || snap.AttemptID != cmd.ExpectedAttemptID:
			return s.refuse(&m, conflict("hold_target_stale", "The hold target is stale."))
		case snap.Generation != cmd.ExpectedHoldGeneration:
			return s.refuse(&m, conflict("hold_generation_stale", "The hold generation is stale."))
		case cmd.Action != "cancel" && !workerWaiting(s, snap.OperationID, snap.ToolCallID):
			return s.refuse(&m, held("worker_not_waiting", "The parked worker is no longer available."))
		case cmd.Action != "cancel" && snap.State != holdOpen:
			return s.refuse(&m, conflict("hold_state_stale", "The hold is no longer open."))
		case cmd.Action == "cancel" && snap.State != holdOpen && snap.State != holdRuled:
			return s.refuse(&m, conflict("hold_state_stale", "The hold is no longer cancellable."))
		case cmd.Action == "approve_proposal" && (snap.Proposal == nil || snap.Proposal.ProposalID != cmd.ProposalID):
			return s.refuse(&m, invalid("proposal_mismatch", "The approval does not name the stored proposal."))
		}
		at := now()
		if cmd.Action == "cancel" {
			for _, res := range cur.Results {
				if terminalAttempt(res.Outcome) {
					return s.refuse(&m, conflict("attempt_terminal", "The attempt already has a terminal result."))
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
		m.RulingID = seam.NewOpaqueID()
		h.Ruling = &rulingDoc{ID: m.RulingID, ReceiptID: m.ReceiptID, CommandID: cmd.CommandID, Action: cmd.Action, Reply: reply, ProposalID: cmd.ProposalID, CreatedAt: at}
		h.State, h.UpdatedAt = holdRuled, at
		h.Generation++
		m.Applied, m.Disposition, m.HoldGeneration = true, "ruling_recorded", h.Generation
		r.touch()
		m.Revision = r.Revision
		r.appendLog("worker_hold_ruled", string(snap.TaskID), string(snap.AttemptID), "ruling_recorded", "")
		return nil
	})
	if err != nil {
		return seam.DAGHoldMutation{}, err
	}
	s.log.Info("worker hold command", "module", "dag", "run_id", cmd.RunID, "hold_id", cmd.HoldID, "action", cmd.Action, "applied", m.Applied, "disposition", m.Disposition)
	return m, nil
}

// refuse records the cause on m. It returns nil so the run is not rewritten.
func (s *Store) refuse(m *seam.DAGHoldMutation, cause error) error {
	m.Applied, m.Disposition, m.Error = false, "refused", holdTyped(cause)
	s.log.Info("worker hold command refused", "module", "dag", "run_id", m.RunID, "hold_id", m.HoldID, "cause", diagnosticCause(cause))
	return nil
}

func validateHoldCommand(c seam.DAGHoldRulingCommand) error {
	if !validHoldID(c.CommandID) || !validHoldID(c.TraceID) || !validHoldID(c.RunID) || !validHoldID(c.TaskID) || !validHoldID(c.ExpectedAttemptID) || !validHoldID(c.HoldID) || c.ExpectedHoldGeneration <= 0 {
		return invalid("hold_command_shape", "The hold ruling command is incomplete.")
	}
	switch c.Action {
	case "reply":
		if !validHoldText(c.Reply, 8192, true) || c.ProposalID != "" {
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
