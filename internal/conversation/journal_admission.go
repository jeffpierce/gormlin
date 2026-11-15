package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) activeDispatchForConversation(_ context.Context, conversationID seam.OpaqueID) (string, error) {
	active := activeIntentsFor(string(conversationID))
	if len(active) == 0 {
		return "", nil
	}
	return active[0].OperationID, nil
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
	claim := commandClaimFromContext(ctx)
	owned := claim == nil
	var err error
	if owned {
		claim, err = reserveOwnedCommand(commandOwnerDispatch, cmd.CommandID, guiCommandReservationIdentity(cmd))
	} else {
		claim, err = requireCommandClaim(ctx, cmd.CommandID)
	}
	if err != nil {
		return err
	}
	completed := false
	if owned {
		defer func() { claim.finish(completed) }()
	}
	if claim.existing {
		return journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This command was already admitted; inspect its existing operation instead of resending.")
	}
	ctx = withCommandClaim(ctx, claim)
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
					cause = retry.Err.Error() // local file error text; no transcript bodies
				}
				s.log.Warn("conversation.dispatch.interrupted_observation_pending", "effect", "the send waits for the interrupted operation to settle", "module", "conversation", "operation_id", operationID,
					"conversation_id", cmd.ConversationID, "cause_type", retry.Cause, "cause", cause, "attempt", attempt,
					"decision_point", "send_admission", "max_attempts", interruptedAdmissionAttempts)
			}
			if attempt >= interruptedAdmissionAttempts {
				s.log.Warn("conversation.dispatch.interrupted_admission_refused", "effect", "the send is refused until the interrupted operation settles", "module", "conversation", "operation_id", operationID,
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
	if len(cmd.InboxItems) != 0 {
		if err := claim.markPossibleEffectFor(accepted.OperationID); err != nil {
			return err
		}
	}
	if err := s.claimInboxStart(ctx, cmd, accepted.OperationID); err != nil {
		if errors.Is(err, errInboxLifecycleChanged) {
			return journalError(seam.CodeGenerationStale, "inbox_batch_changed", "Pending inputs changed; the host will gather the complete batch.")
		}
		return err
	}
	// persistDispatchAdmission admits the dispatch intent (joinAdmitDispatch)
	// before it keeps the accepted frame, so the frame has an owner.
	admissionEntered := false
	defer func() {
		if value := recover(); value != nil {
			if admissionEntered {
				_ = markInboxStartEntered(ctx, cmd.ConversationID, accepted.OperationID)
			}
			panic(value)
		}
	}()
	if err := s.persistDispatchAdmission(ctx, cmd, accepted, true, &admissionEntered, nil, nil); err != nil {
		if admissionEntered {
			if markErr := markInboxStartEntered(ctx, cmd.ConversationID, accepted.OperationID); markErr != nil {
				err = errors.Join(err, markErr)
			}
		}
		if claimErr := s.settleInboxClaimAdmission(ctx, cmd.InboxItems, accepted.OperationID, admissionEntered); claimErr != nil {
			err = errors.Join(claimErr, err)
		}
		if admissionEntered && inboxStartFromContext(ctx) != nil {
			return &seam.InboxStartAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: err}
		}
		return err
	}
	if err := markInboxStartEntered(ctx, cmd.ConversationID, accepted.OperationID); err != nil {
		return &seam.InboxStartAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: err}
	}
	if err := s.settleInboxClaimAdmission(ctx, cmd.InboxItems, accepted.OperationID, true); err != nil {
		if inboxStartFromContext(ctx) != nil {
			return &seam.InboxStartAdmissionUnsettledError{OperationID: accepted.OperationID, Cause: err}
		}
		return err
	}
	s.log.Info("conversation.dispatch.admitted", "module", "conversation", "operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "head_id", cmd.ConversationHeadID, "generation", cmd.ExpectedConversationGeneration, "attachment_id", cmd.Origin.AttachmentID, "endpoint_id", cmd.Origin.Endpoint.EndpointID)
	if fwd := cmd.BrowserAnswerForward; fwd != nil {
		s.log.Info("browser.answer.forward.admitted", "module", "browser", "answer_id", fwd.AnswerID,
			"operation_id", accepted.OperationID, "command_id", cmd.CommandID, "trace_id", accepted.TraceID,
			"conversation_id", cmd.ConversationID, "standing_route_id", fwd.StandingRouteID,
			"route_revision", fwd.ExpectedRouteRevision, "endpoint_id", cmd.Origin.Endpoint.EndpointID)
	}
	completed = true
	return nil
}

func (s *Store) MarkDispatchStarted(_ context.Context, operationID seam.OpaqueID) error {
	now := time.Now().UTC()
	started := false
	updateDispatchIntent(string(operationID), func(d *dispatchIntent) {
		if d.Active && (d.State == "accepted" || d.State == "started") {
			d.State = "started"
			if d.EffectStartedAt == nil {
				d.EffectStartedAt = &now
			}
			started = true
		}
	})
	if !started {
		return journalError(seam.CodeConversationBusy, "dispatch_not_reserved", "The dispatch no longer owns an active reservation.")
	}
	s.log.Debug("conversation.dispatch.effect_authorized", "module", "conversation", "operation_id", operationID)
	return nil
}

// admitCommandIntent keeps the accepted command in process for the lifetime of
// its operation.
func admitCommandIntent(cmd seam.SendCommand, accepted seam.Accepted) error {
	commandJSON, err := json.Marshal(cmd)
	if err != nil {
		return err
	}
	accepted.Delivery = nil
	accepted.Input = &cmd.Input
	accepted.InboxItems = cmd.InboxBatch
	acceptedJSON, err := json.Marshal(accepted)
	if err != nil {
		return err
	}
	originJSON, err := json.Marshal(struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{cmd.Origin, cmd.Origin.Endpoint})
	if err != nil {
		return err
	}
	origin := *cmd.Origin
	origin.Endpoint = cmd.Origin.Endpoint
	return admitDispatchIntent(dispatchIntent{OperationID: string(accepted.OperationID), CommandID: string(cmd.CommandID),
		ConversationID: string(cmd.ConversationID), ExpectedHeadID: string(cmd.ConversationHeadID),
		ExpectedGeneration: int64(cmd.ExpectedConversationGeneration), CommandJSON: string(commandJSON),
		AcceptedJSON: string(acceptedJSON), OriginJSON: string(originJSON), State: "accepted", Active: true,
		AcceptedAt: time.Now().UTC(), Accepted: accepted, Origin: origin})
}

// settleDispatchIntent ends the operation's reservation with its outcome.
// A late result from the original host must not undo an explicit recovery
// action, so recovered and abandoned states are left as they are.
func settleDispatchIntent(ctx context.Context, operationID, outcome string) error {
	now := time.Now().UTC()
	settled := false
	updateDispatchIntent(operationID, func(d *dispatchIntent) {
		switch d.State {
		case "recovered_completed", "abandoned_terminal", "abandoned_unobserved":
			return
		}
		d.Active, d.State, d.TerminalAt, settled = false, outcome, &now, true
	})
	if !settled {
		return nil
	}
	settleOperationAttempts(seam.OpaqueID(operationID), outcome)
	return settlePolicyParks(ctx, operationID, outcome)
}
