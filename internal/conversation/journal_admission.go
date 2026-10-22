package conversation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) activeDispatchForConversation(ctx context.Context, conversationID seam.OpaqueID) (string, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Close()
	var operationID string
	err = tx.QueryRow(ctx, `SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND active=1 ORDER BY accepted_at LIMIT 1`, conversationID).Scan(&operationID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return operationID, err
}

var _ seam.DispatchJournal = (*Store)(nil)

func journalError(code seam.Code, cause, message string) error {
	return seam.TypedError{Code: code, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationUserAction,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "conversation.journal", Type: cause}}
}

// BeginDispatch reserves the exact head across hosts and retains original input
// before any remote effect. Endpoint validation and head checks share this write.
func (s *Store) BeginDispatch(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Kind != "local-gui" {
		return journalError(seam.CodeAttachmentStale, "missing_origin", "A live conversation attachment is required.")
	}
	// A durable active row can outlive the in-memory operation that created it.
	// Re-observe and settle that exact reservation before admission. Unknown
	// observations retry automatically; they never become an idle proof or a
	// terminal user-facing lock. A bounded wait refuses only this send, naming
	// the cause; the next send observes again.
	logged, attempt := map[string]bool{}, 0
	for {
		operationID, err := s.activeDispatchForConversation(ctx, cmd.ConversationID)
		if err != nil {
			return err
		}
		if operationID == "" {
			break
		}
		settled, err := s.healActiveDispatch(ctx, operationID)
		if err != nil {
			var retry interruptedRetryError
			if !errors.As(err, &retry) {
				return err
			}
			attempt++
			if key := operationID + "\x00" + retry.Cause; !logged[key] {
				logged[key] = true
				cause := ""
				if retry.Err != nil {
					cause = retry.Err.Error() // local ledger/file error text; no transcript bodies
				}
				s.log.Warn("conversation.dispatch.interrupted_observation_pending", "module", "conversation", "operation_id", operationID,
					"conversation_id", cmd.ConversationID, "cause_type", retry.Cause, "cause", cause, "attempt", attempt,
					"decision_point", "send_admission", "max_attempts", interruptedAdmissionAttempts)
			}
			if attempt >= interruptedAdmissionAttempts {
				s.log.Warn("conversation.dispatch.interrupted_admission_refused", "module", "conversation", "operation_id", operationID,
					"conversation_id", cmd.ConversationID, "cause_type", retry.Cause, "attempts", attempt, "reason", "interrupted_settlement_pending")
				return interruptedPendingError(retry)
			}
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			continue
		}
		if !settled {
			return journalError(seam.CodeConversationBusy, "operation_still_active", "A reply is still running for this conversation.")
		}
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = s.claimInboxStartTx(ctx, tx, cmd, accepted.OperationID); err != nil {
		if errors.Is(err, errInboxLifecycleChanged) {
			if commitErr := tx.Commit(); commitErr != nil {
				return commitErr
			}
			return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
		}
		return err
	}
	if err = s.persistDispatchAdmissionTx(ctx, tx, cmd, accepted, true); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.log.Info("conversation.dispatch.admitted", "module", "conversation", "operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "head_id", cmd.ConversationHeadID, "generation", cmd.ExpectedConversationGeneration, "attachment_id", cmd.Origin.AttachmentID, "endpoint_id", cmd.Origin.Endpoint.EndpointID)
	if fwd := cmd.BrowserAnswerForward; fwd != nil {
		s.log.Info("browser.answer.forward.admitted", "module", "browser", "answer_id", fwd.AnswerID,
			"operation_id", accepted.OperationID, "command_id", cmd.CommandID, "trace_id", accepted.TraceID,
			"conversation_id", cmd.ConversationID, "standing_route_id", fwd.StandingRouteID,
			"route_revision", fwd.ExpectedRouteRevision, "endpoint_id", cmd.Origin.Endpoint.EndpointID)
	}
	return nil
}

func (s *Store) MarkDispatchStarted(ctx context.Context, operationID seam.OpaqueID) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(ctx, `UPDATE dispatch_intents SET state='started',effect_started_at=COALESCE(effect_started_at,?)
		WHERE operation_id=? AND active=1 AND state IN ('accepted','started')`, time.Now().UTC().Format(time.RFC3339Nano), operationID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return journalError(seam.CodeConversationBusy, "dispatch_not_reserved", "The dispatch no longer owns an active durable reservation.")
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.log.Debug("conversation.dispatch.effect_authorized", "module", "conversation", "operation_id", operationID)
	return nil
}

func settleDispatchIntentTx(ctx context.Context, tx *ledger.WriteTx, operationID, outcome string) error {
	// Missing intent is legacy coverage. The terminal receipt is still retained.
	active := 0
	// A late result from the original host must not undo an explicit recovery
	// action committed by another host, especially by reactivating uncertainty.
	result, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=?,state=?,terminal_at=? WHERE operation_id=?
		AND state NOT IN ('recovered_completed','abandoned_terminal','abandoned_unknown')`,
		active, outcome, time.Now().UTC().Format(time.RFC3339Nano), operationID)
	if err != nil {
		return fmt.Errorf("settle durable dispatch: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("settle durable dispatch result: %w", err)
	}
	if count == 0 {
		return nil
	}
	if count != 1 {
		return fmt.Errorf("settle durable dispatch: operation identity matched %d rows", count)
	}
	return settlePolicyParksTx(ctx, tx, operationID, outcome)
}
