package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) EnrollWorkExecution(ctx context.Context, p *WorkProducer, c seam.WorkExecutionEnroll) (out seam.WorkExecutionEnrollment, err error) {
	if err = p.validFor(s); err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out, err = s.enrollWorkExecutionTx(ctx, tx, p, c)
	if err != nil {
		return out, err
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	s.log.Info("conversation.work.execution_enrolled", "receipt", true, "module", "conversation", "work_origin_id", out.Command.WorkOriginID, "sequence", out.Sequence, "origin_kind", out.OriginKind, "conversation_id", out.Target.ConversationID, "config_revision", out.Command.ExpectedConfigRevision)
	return out, nil
}
func (s *Store) ReadWorkExecution(ctx context.Context, p *WorkProducer, origin seam.OpaqueID) (out seam.WorkExecutionSnapshot, err error) {
	if err = p.validFor(s); err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	return s.ReadWorkExecutionTx(ctx, tx, p, origin)
}

// ReadWorkExecutionTx reads one execution snapshot from the caller's read
// transaction. It keeps enrollment, plan, decision, invocation, and result
// observations on one ledger snapshot for projections that already hold a
// wider read transaction.
func (s *Store) ReadWorkExecutionTx(ctx context.Context, tx *ledger.ReadTx, p *WorkProducer, origin seam.OpaqueID) (out seam.WorkExecutionSnapshot, err error) {
	if s == nil || s.ledger == nil || tx == nil || !tx.BelongsTo(s.ledger) {
		return out, errors.New("conversation: execution read transaction is not owned by store")
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	key, err := producerKey(p.identity)
	if err != nil {
		return out, err
	}
	out.Enrollment, err = s.readExecutionEnrollment(ctx, tx, key, origin)
	if err != nil {
		return out, err
	}
	if out.Enrollment.Producer != p.identity {
		return out, producerUnavailable("producer_scope_mismatch")
	}
	if out.Enrollment.OriginKind == "child" {
		out.Stop, err = readChildStopTx(ctx, tx, p, origin)
		if err != nil {
			return out, err
		}
		out.OperatorStop, err = readWorkOperatorStopTx(ctx, tx, p, origin)
		if err != nil {
			return out, err
		}
	}
	out.CurrentTarget, err = coordinateTx(ctx, tx, out.Enrollment.Target.ConversationID)
	if err != nil {
		return out, err
	}
	if out.CurrentTarget.StandingAgentID != out.Enrollment.Target.StandingAgentID {
		return out, generationStale("execution_target_identity")
	}
	var active int
	err = tx.QueryRow(ctx, "SELECT active FROM dispatch_intents WHERE conversation_id=? AND active=1", out.CurrentTarget.ConversationID).Scan(&active)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	out.Active = active != 0
	if inv, e := readLatestWorkInvocationTx(ctx, tx, key, origin, s.transcriptFiles); e == nil {
		if err = readOriginalWorkResultTx(ctx, tx, &inv, s.transcriptFiles); err != nil {
			return out, err
		}
		out.Invocation = &inv.Invocation
		var commandID, phase, successorJSON string
		rollErr := tx.QueryRow(ctx, "SELECT command_id,phase,COALESCE(successor_json,'') FROM conversation_context_rollovers WHERE source_operation_id=?", inv.OperationID).Scan(&commandID, &phase, &successorJSON)
		if rollErr != nil && !errors.Is(rollErr, sql.ErrNoRows) {
			return out, rollErr
		}
		if rollErr == nil {
			out.RolloverCommandID = seam.OpaqueID(commandID)
			switch phase {
			case "started", "handoff_ready":
				out.RolloverPending = true
			case "committed":
				var committed seam.ConversationCoordinate
				if json.Unmarshal([]byte(successorJSON), &committed) != nil || committed.ConversationID == "" || committed.StandingAgentID != out.Enrollment.Target.StandingAgentID {
					return out, admissionProtocol("work_rollover_successor", "The committed work successor is invalid.")
				}
				successor, e := coordinateTx(ctx, tx, committed.ConversationID)
				if e != nil {
					return out, e
				}
				if successor.StandingAgentID != committed.StandingAgentID {
					return out, admissionProtocol("work_rollover_successor", "The committed work successor is unavailable.")
				}
				out.CurrentTarget = successor
				if err = tx.QueryRow(ctx, "SELECT count(*) FROM dispatch_intents WHERE conversation_id=? AND active=1", successor.ConversationID).Scan(&active); err != nil {
					return out, err
				}
				out.Active = active != 0
			}
		}
	} else if !isWorkInvocationMissing(e) {
		return out, e
	}
	out.Plan, _, err = readExecutionPlan(ctx, tx, origin)
	if err != nil {
		return out, err
	}
	if out.Plan != nil && (out.Plan.ProducerRevision != out.Enrollment.Command.ProducerRevision || out.Plan.Target.StandingAgentID != out.CurrentTarget.StandingAgentID) {
		return out, admissionProtocol("execution_plan_scope", "The plan is outside its enrollment scope.")
	}
	out.Decision, err = s.checkedExecutionDecision(ctx, tx, p, out.Plan)
	if err != nil {
		return out, err
	}
	if err = p.validFor(s); err != nil {
		return out, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if len(raw) > 16<<20 {
		return seam.WorkExecutionSnapshot{}, admissionProtocol("execution_bounds", "The execution snapshot exceeds its bound.")
	}
	return out, nil
}
