package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func (a *Authority) startInboxTurn(coord seam.AttachmentCoordinate) {
	store := a.store.(seam.InboxStore)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	resolved, pending, resolveErr := a.resolveContextInbox(ctx, coord)
	if resolveErr != nil || pending {
		if resolveErr != nil {
			a.log.Warn("message: context inbox resolution failed", "effect", "queued inbox items are not started", "module", "message", "conversation_id", coord.ConversationID, "cause", resolveErr)
		}
		return
	}
	coord = resolved
	for ctx.Err() == nil {
		items, err := store.PrepareInboxStart(ctx, coord.ConversationID)
		if err != nil || len(items) == 0 {
			if err != nil {
				a.log.Error("message: inbox read failed", "module", "message", "conversation_id", coord.ConversationID, "cause", typedCauseType(err))
			}
			return
		}
		ids := inboxIDs(items)
		if items[0].Send == nil {
			failure := seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The saved input has no dispatch context.", UnderlyingCause: seam.UnderlyingCause{Source: "message.inbox", Type: "inbox_send_context_missing"}}
			a.finishInboxStartFailure(store, coord, ids, "", failure)
			return
		}
		cmd := *items[0].Send
		cmd.ConversationID = coord.ConversationID
		cmd.CommandID, cmd.MessageID = seam.NewOpaqueID(), seam.NewOpaqueID()
		cmd.InboxItems = ids
		cmd.InboxBatch = items
		cmd.Input = seam.InboxContent(items)
		cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: coord}
		cmd.Origin.Transport = inboxTransport(items)
		operator := true
		for _, item := range items {
			if item.Origin != "operator" {
				operator = false
				break
			}
		}
		cmd.Origin.InboxOperator = &operator
		choice := seam.ConversationModelChoice{Source: "none"}
		// The route is resolved again at delivery, so only that host read may
		// qualify a later preference write for an accumulated inbox turn.
		cmd.ModelChoiceRevision = nil
		if choices, ok := a.store.(seam.ConversationModelChoiceStore); ok {
			currentChoice, choiceErr := choices.ReadConversationModelChoice(ctx, coord.Endpoint, coord.ConversationID, nil)
			if choiceErr != nil {
				a.finishInboxStartFailure(store, coord, ids, "", choiceErr)
				return
			}
			choice = currentChoice
			revision := currentChoice.Revision
			cmd.ModelChoiceRevision = &revision
		}
		selectionSource, derivedSource, preserved := selectInboxModelChoice(&cmd, choice)
		a.logInboxModelSelection(cmd, coord, selectionSource, derivedSource, preserved)
		holdStore, ok := a.store.(seam.InboxStartHoldStore)
		if !ok {
			a.log.Warn("message: inbox admission hold unavailable", "module", "message", "conversation_id", coord.ConversationID,
				"effect", "the queued batch remains available without starting a send")
			return
		}
		holdCtx, hold, holdErr := holdStore.ReserveInboxStart(ctx, cmd)
		if holdErr != nil {
			if inboxBatchChanged(holdErr) {
				continue
			}
			a.log.Warn("message: inbox admission hold deferred", "module", "message", "conversation_id", coord.ConversationID,
				"cause_type", typedCauseType(holdErr), "effect", "the queued batch remains available without starting a send")
			return
		}
		if hold == nil {
			return
		}
		sink := &inboxOperationSink{authority: a, store: store, ids: ids}
		accepted, sendErr := a.Send(withInboxStartReservation(holdCtx, hold), cmd, sink)
		if accepted.State == seam.AcceptanceAccepted && accepted.OperationID != "" {
			if sendErr != nil {
				a.log.Warn("message: accepted inbox delivery notification failed", "module", "message", "conversation_id", coord.ConversationID,
					"command_id", cmd.CommandID, "operation_id", accepted.OperationID, "cause_type", typedCauseType(sendErr),
					"effect", "the accepted operation retains the original batch")
			} else {
				a.log.Info("message: inbox next turn started", "module", "message", "conversation_id", coord.ConversationID, "operation_id", accepted.OperationID, "item_count", len(ids), "model_delivery", false)
			}
			return
		}
		if sendErr != nil {
			var unsettled *seam.InboxStartAdmissionUnsettledError
			if errors.As(sendErr, &unsettled) {
				a.log.Warn("message: inbox admission unresolved", "module", "message", "conversation_id", coord.ConversationID,
					"command_id", cmd.CommandID, "operation_id", unsettled.OperationID, "cause_type", typedCauseType(unsettled.Cause),
					"effect", "the original queued batch remains held without a second send")
				return
			}
			if inboxBatchChanged(sendErr) {
				a.log.Debug("message: inbox batch refreshed", "module", "message", "conversation_id", coord.ConversationID, "item_count", len(ids), "cause", typedCauseType(sendErr))
				continue
			}
			a.finishInboxStartFailure(store, coord, ids, "", sendErr)
			return
		}
		if accepted.State != seam.AcceptanceAccepted || accepted.OperationID == "" {
			failure := errors.New("inbox turn was not accepted")
			if accepted.Error != nil {
				failure = *accepted.Error
			}
			if inboxBatchChanged(failure) {
				a.log.Debug("message: inbox batch refreshed", "module", "message", "conversation_id", coord.ConversationID, "item_count", len(ids), "cause", typedCauseType(failure))
				continue
			}
			a.finishInboxStartFailure(store, coord, ids, "", failure)
			return
		}
	}

}

func selectInboxModelChoice(cmd *seam.SendCommand, choice seam.ConversationModelChoice) (source, derivedSource string, preserved bool) {
	if choice.Source == "saved" && choice.RouteModel != nil {
		cmd.RouteModel = choice.RouteModel
		cmd.ExecutionMode = choice.RouteModel.ExecutionMode
		cmd.ModelBindingID = ""
		cmd.ExpectedBinding = nil
		cmd.ExpectedCredentialReference = ""
		return "saved", "", true
	}
	if cmd.RouteModel != nil {
		cmd.ExecutionMode = cmd.RouteModel.ExecutionMode
		cmd.ModelBindingID = ""
		cmd.ExpectedBinding = nil
		return "pending_route", "", true
	}
	if cmd.ModelBindingID != "" || cmd.ExpectedBinding != nil {
		return "pending_binding", "", true
	}
	if choice.RouteModel != nil {
		cmd.RouteModel = choice.RouteModel
		cmd.ExecutionMode = choice.RouteModel.ExecutionMode
		return "defaultsource", string(choice.Source), false
	}
	return "defaultsource", string(choice.Source), false
}

func (a *Authority) logInboxModelSelection(cmd seam.SendCommand, coord seam.AttachmentCoordinate, source, derivedSource string, preserved bool) {
	attrs := []any{"module", "message", "conversation_id", coord.ConversationID, "command_id", cmd.CommandID,
		"config_revision", cmd.ConfigRevision.String(), "selection_source", source, "selection_preserved", preserved}
	if derivedSource != "" {
		attrs = append(attrs, "derived_source", derivedSource)
	}
	if choice := cmd.RouteModel; choice != nil {
		attrs = append(attrs, "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
			"route_type_id", choice.RouteTypeID, "billing_lane_id", choice.BillingLaneID,
			"vendor_model_id", choice.VendorModelID, "execution_mode", choice.ExecutionMode)
	} else if binding := cmd.ExpectedBinding; binding != nil {
		attrs = append(attrs, "model_binding_id", binding.ModelBindingID, "account_id", binding.AccountID,
			"route_instance_id", binding.RouteInstanceID, "route_type_id", binding.RouteTypeID,
			"billing_lane_id", binding.BillingLaneID, "vendor_model_id", binding.VendorModelID,
			"execution_mode", binding.ExecutionMode)
	} else if cmd.ModelBindingID != "" {
		attrs = append(attrs, "model_binding_id", cmd.ModelBindingID)
	}
	a.log.Info("message: inbox model selection resolved", attrs...)
}

func inboxTransport(items []seam.InboxItem) string {
	if len(items) == 0 {
		return ""
	}
	transport := items[0].Transport
	for _, item := range items[1:] {
		if item.Transport != transport {
			return "mixed"
		}
	}
	return transport
}

func (a *Authority) finishInboxStartFailure(store seam.InboxStore, coord seam.AttachmentCoordinate, ids []seam.OpaqueID, op seam.OpaqueID, err error) {
	// Another real owner or a changed unclaimed batch is not failed input.
	// The active owner's terminal hint and normal activation discover it again.
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code == seam.CodeConversationBusy {
		return
	}
	if inboxBatchChanged(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return
	}
	state, cause := seam.InboxStateFailed, typedCauseType(err)

	if finishErr := store.FinishInbox(context.Background(), ids, op, state, cause); finishErr != nil {
		a.log.Error("message: inbox start retention failed", "module", "message", "cause", typedCauseType(finishErr))
	}
	a.noticeInboxRefusal(coord, ids, err)
}

// JournalSink owns the actual stream and results. The frontend learns this new
// operation through durable frames, so a reload cannot lose a pending send.
type inboxOperationSink struct {
	authority *Authority
	store     seam.InboxStore
	ids       []seam.OpaqueID
}

func (s *inboxOperationSink) Accepted(ev seam.Accepted) error {
	if ev.State != seam.AcceptanceAccepted {
		return nil
	}
	s.authority.mu.Lock()
	if op := s.authority.inFlight[ev.OperationID]; op != nil {
		op.inboxStartItems = append([]seam.OpaqueID(nil), s.ids...)
	}
	s.authority.mu.Unlock()
	return nil
}
func (*inboxOperationSink) Emit(seam.StreamEvent) error { return nil }
func (*inboxOperationSink) Result(seam.Result) error    { return nil }
func (*inboxOperationSink) Error(seam.ErrorEvent) error { return nil }

// A writer detected an arrival/edit between the host snapshot and atomic
// admission. Re-read in this same pump; no refusal, cap, or user retry wall.
func inboxBatchChanged(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && (typed.UnderlyingCause.Type == "inbox_input_changed" || typed.UnderlyingCause.Type == "inbox_batch_changed")
}
