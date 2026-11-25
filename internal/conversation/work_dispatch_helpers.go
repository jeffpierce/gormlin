package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// persistDispatchAdmission is shared by both ingress paths. The caller owns
// the writer and adds its ingress-specific authority before this common fence.
func (s *Store) persistDispatchAdmission(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, requireGUI bool, admissionAttempted *bool, workAdmission func() error, workCommand *seam.WorkDispatchCommand) error {
	if cmd.Origin == nil || cmd.CommandID == "" || accepted.OperationID == "" {
		return journalError(seam.CodeAttachmentStale, "missing_origin", "A live conversation attachment is required.")
	}
	claim, err := requireCommandClaim(ctx, cmd.CommandID)
	if err != nil {
		return err
	}
	if cmd.BrowserAnswerForward != nil && (!requireGUI || cmd.Origin.Kind != "local-gui") {
		return journalError(seam.CodeAttachmentStale, "forward_non_gui", "Browser answer forwarding is available only from a live GUI attachment.")
	}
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
	if len(commandJSON) > maxJournalPayload || len(acceptedJSON) > maxJournalPayload {
		return journalError(seam.CodeProtocolUnqualified, "input_too_large", "The accepted input exceeds the durable frame size limit.")
	}
	if s.configRevisionCheck != nil {
		revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
		if err != nil || revision == 0 {
			return journalError(seam.CodeConfigInvalid, "config_revision_missing", "The accepted configuration revision is unavailable.")
		}
		if err := s.configRevisionCheck(ctx, revision); err != nil {
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.Code != seam.CodeConfigStale {
				return err
			}
			// A setting changed between acceptance and this write. Refusing the
			// message here protected nothing: dispatch validates the live
			// binding and account (ValidateWorkDispatch) before any paid call,
			// so an unrelated setting change must not cost the operator a send.
			s.log.Info("conversation: settings changed after the message was accepted; admitting it", "module", "conversation",
				"conversation_id", cmd.ConversationID, "command_id", cmd.CommandID, "operation_id", accepted.OperationID,
				"accepted_config_revision", revision, "cause", typed.UnderlyingCause.Type,
				"effect", "dispatch validates the live binding before any provider call")
		}
	}
	head, err := readCoordinate(ctx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if head.HeadID != cmd.ConversationHeadID || head.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeGenerationStale, "stale_admission_head", "The conversation head changed before durable admission.")
	}
	if admitted, err := joinCommandAdmitted(ctx, cmd.CommandID); err != nil {
		return err
	} else if admitted {
		return journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This message was already sent; it was not sent again.")
	}
	if _, reserved, err := joinActiveDispatch(ctx, cmd.ConversationID); err != nil {
		return err
	} else if reserved {
		return journalError(seam.CodeConversationBusy, "durable_conversation_reserved", "A reply is still being settled for this conversation.")
	}
	if requireGUI {
		if accepted.NativeCatalogRefresh != nil {
			if err := claim.markPossibleEffectFor(accepted.OperationID); err != nil {
				return err
			}
		}
		if err := s.consumeNativeCatalogRefresh(ctx, cmd, accepted); err != nil {
			return err
		}
	}
	if cmd.BrowserAnswerForward != nil {
		if err := claim.markPossibleEffectFor(accepted.OperationID); err != nil {
			return err
		}
	}
	if err := s.admitBrowserAnswerForward(ctx, cmd, accepted); err != nil {
		return err
	}
	// The admission line keeps the operator's input durable from this moment,
	// so a process death mid-turn cannot lose it.
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	// A goal-start marker and its goal-file save cannot cross an accepted
	// intent that has not yet reached its durable admission line.
	err = func() error {
		unlock := lockAcceptedWork(cmd.ConversationID)
		defer unlock()
		admit := workAdmission
		if admit == nil {
			admit = func() error { return joinAdmitDispatch(ctx, cmd, accepted, *cmd.Origin, cmd.Origin.Endpoint) }
		}
		if err := claim.markPossibleEffectFor(accepted.OperationID); err != nil {
			return err
		}
		if err := admit(); err != nil {
			return err
		}
		// joinAdmitDispatch either returns before changing journal.intents or
		// returns success after installing the owner under journal.mu.
		*admissionAttempted = true
		if workCommand != nil {
			_, err := files.AppendWorkAdmission(ctx, string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), acceptedJSON, *cmd.Origin, *workCommand)
			return err
		}
		_, err := files.AppendAdmission(ctx, string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), acceptedJSON, *cmd.Origin)
		return err
	}()
	if err != nil {
		return err
	}
	s.log.Debug("conversation.turn_admission.persisted", "module", "conversation", "operation_id", accepted.OperationID,
		"conversation_id", cmd.ConversationID, "generation", cmd.ExpectedConversationGeneration, "accepted_bytes", len(acceptedJSON))
	return s.completeDispatchAdmissionAfterAppend(ctx, cmd, accepted, acceptedJSON, requireGUI)
}

// completeDispatchAdmissionAfterAppend can resume the exact operation after
// its admission line is verified. Reused frames must match, not just share a key.
func (s *Store) completeDispatchAdmissionAfterAppend(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, acceptedJSON []byte, requireGUI bool) error {
	return s.completeDispatchAdmissionWithChoice(ctx, cmd, accepted, acceptedJSON, requireGUI, false)
}

func (s *Store) completeDispatchAdmissionWithChoice(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, acceptedJSON []byte, requireGUI, choiceLocked bool) error {
	stored, err := appendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: accepted.OperationID, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: acceptedJSON, CreatedAt: accepted.CreatedAt})
	if err != nil {
		return err
	}
	if stored.ConversationID != cmd.ConversationID || stored.OperationID != accepted.OperationID || stored.SchemaVersion != seam.SchemaAccepted || stored.EventKey != "accepted" || string(stored.Payload) != string(acceptedJSON) {
		return journalError(seam.CodeProtocolUnqualified, "accepted_frame_changed", "The existing accepted frame does not match the original admission.")
	}
	changedTitle, err := setPendingInputTitle(ctx, cmd.ConversationID, dispatchTitleInput(cmd))
	if err != nil {
		return err
	}
	// A prior title append may have reached disk before reporting an error,
	// without its catalog bump. Reconciliation invalidates that view once the
	// exact admission is verified even if the title is now already derived.
	if changedTitle || (choiceLocked && firstInputTitle(dispatchTitleInput(cmd)) != "") {
		if err = bumpCatalogRevision(ctx); err != nil {
			return err
		}
	}
	if accepted.SelectedRouteModel != nil {
		if requireGUI {
			// The conversation remembers what the operator chose. For a pool that
			// is the pool: it picks a member per message (seam.RouteModelIntent.PoolID),
			// and the accepted member is this turn's frozen coordinate only. Saving
			// the member made a pool one-shot (witnessed 2026-11-04 00:22).
			choice := accepted.SelectedRouteModel.RouteModelIntent
			if cmd.ChosenFromPool != nil {
				choice = *cmd.ChosenFromPool
			}
			current, changed, reason, err := rememberDispatchedChoiceWithLock(ctx, cmd.ConversationID, choice, cmd.ModelChoiceRevision, choiceLocked)
			if err != nil {
				return err
			}
			if !changed {
				s.log.Info("conversation.model_choice.preserved", "module", "conversation", "command_id", cmd.CommandID,
					"operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID, "revision", current.revision,
					"reason", reason, "effect", "accepted send keeps its selected route; saved choice unchanged")
				return nil
			}
			revision := current.revision
			s.log.Info("conversation.model_choice.set", "module", "conversation", "command_id", cmd.CommandID,
				"conversation_id", cmd.ConversationID, "account_id", accepted.SelectedRouteModel.AccountID,
				"route_instance_id", accepted.SelectedRouteModel.RouteInstanceID,
				"vendor_model_id", accepted.SelectedRouteModel.VendorModelID, "pool_id", choice.PoolID,
				"revision", revision, "prior_revision", revision-1)
		} else if err := s.seedAcceptedWorkRouteModelChoiceWithLock(ctx, cmd, accepted, choiceLocked); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedAcceptedWorkRouteModelChoice(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	return s.seedAcceptedWorkRouteModelChoiceWithLock(ctx, cmd, accepted, false)
}

func (s *Store) seedAcceptedWorkRouteModelChoiceWithLock(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, choiceLocked bool) error {
	if cmd.Origin == nil || cmd.Origin.Work == nil || accepted.SelectedRouteModel == nil {
		return nil
	}
	choice := accepted.SelectedRouteModel.RouteModelIntent
	if !choice.SelectionComplete() {
		return nil
	}
	mutate := func(prior liveModelChoice, _ bool) (liveModelChoice, bool) {
		if prior.route != nil && prior.route.SelectionComplete() {
			return prior, false
		}
		prior.route = routeModelIntentPointer(choice)
		return prior, true
	}
	var next liveModelChoice
	var changed bool
	var err error
	if choiceLocked {
		_, next, changed, err = mutateConversationChoiceAlreadyLocked(ctx, cmd.ConversationID, mutate)
	} else {
		_, next, changed, err = mutateConversationChoice(ctx, cmd.ConversationID, mutate)
	}
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	revision := next.revision
	s.log.Info("conversation.model_choice.seeded_from_work", "module", "conversation", "command_id", cmd.CommandID,
		"operation_id", accepted.OperationID, "conversation_id", cmd.ConversationID,
		"config_revision", accepted.ConfigRevision.String(), "selection_source", "accepted_work",
		"account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"billing_lane_id", choice.BillingLaneID, "vendor_model_id", choice.VendorModelID,
		"execution_mode", choice.ExecutionMode, "revision", revision, "prior_revision", revision-1)
	return nil
}

// dispatchTitleInput keeps host-authored inbox labels out of derived titles.
// The inbox turn remains unchanged; this only selects title provenance input.
func dispatchTitleInput(cmd seam.SendCommand) seam.Content {
	if len(cmd.InboxBatch) == 0 {
		return cmd.Input
	}
	for _, item := range cmd.InboxBatch {
		if item.Origin == "operator" || item.EditedBy != "" {
			return item.Content
		}
	}
	return seam.Content{}
}
