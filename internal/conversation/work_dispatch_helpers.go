package conversation

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// persistDispatchAdmission is shared by both ingress paths. The caller owns
// the writer and adds its ingress-specific authority before this common fence.
func (s *Store) persistDispatchAdmission(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted, requireGUI bool) error {
	if cmd.Origin == nil || cmd.CommandID == "" || accepted.OperationID == "" {
		return journalError(seam.CodeAttachmentStale, "missing_origin", "A live conversation attachment is required.")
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
			return err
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
		return journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This command was already admitted; inspect its existing operation instead of resending.")
	}
	if _, reserved, err := joinActiveDispatch(ctx, cmd.ConversationID); err != nil {
		return err
	} else if reserved {
		return journalError(seam.CodeConversationBusy, "durable_conversation_reserved", "A reply is still being settled for this conversation.")
	}
	if requireGUI {
		if err := s.consumeNativeCatalogRefresh(ctx, cmd, accepted); err != nil {
			return err
		}
	}
	if err := s.admitBrowserAnswerForward(ctx, cmd, accepted); err != nil {
		return err
	}
	if err := joinAdmitDispatch(ctx, cmd, accepted, *cmd.Origin, cmd.Origin.Endpoint); err != nil {
		return err
	}
	// The admission line keeps the operator's input durable from this moment,
	// so a process death mid-turn cannot lose it.
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if _, err = files.AppendAdmission(ctx, string(cmd.ConversationID), string(accepted.OperationID), int64(cmd.ExpectedConversationGeneration), acceptedJSON, *cmd.Origin); err != nil {
		return err
	}
	s.log.Debug("conversation.turn_admission.persisted", "module", "conversation", "operation_id", accepted.OperationID,
		"conversation_id", cmd.ConversationID, "generation", cmd.ExpectedConversationGeneration, "accepted_bytes", len(acceptedJSON))
	_, err = appendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: accepted.OperationID, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: acceptedJSON, CreatedAt: accepted.CreatedAt})
	if err != nil {
		return err
	}
	changedTitle, err := setPendingInputTitle(ctx, cmd.ConversationID, dispatchTitleInput(cmd))
	if err != nil {
		return err
	}
	if changedTitle {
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
			if cmd.RouteModel != nil && cmd.RouteModel.IsPool() {
				choice = *cmd.RouteModel
			}
			revision, _, err := saveRouteModelChoice(ctx, cmd.ConversationID, choice)
			if err != nil {
				return err
			}
			s.log.Info("conversation.model_choice.set", "module", "conversation", "command_id", cmd.CommandID,
				"conversation_id", cmd.ConversationID, "account_id", accepted.SelectedRouteModel.AccountID,
				"route_instance_id", accepted.SelectedRouteModel.RouteInstanceID,
				"vendor_model_id", accepted.SelectedRouteModel.VendorModelID, "pool_id", choice.PoolID,
				"revision", revision, "prior_revision", revision-1)
		} else if err := s.seedAcceptedWorkRouteModelChoice(ctx, cmd, accepted); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedAcceptedWorkRouteModelChoice(ctx context.Context, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Work == nil || accepted.SelectedRouteModel == nil {
		return nil
	}
	choice := accepted.SelectedRouteModel.RouteModelIntent
	if !choice.SelectionComplete() {
		return nil
	}
	if saved, found, err := joinRouteModelChoice(ctx, cmd.ConversationID); err != nil {
		return err
	} else if found && saved.SelectionComplete() {
		return nil
	}
	revision, _, err := saveRouteModelChoice(ctx, cmd.ConversationID, choice)
	if err != nil {
		return err
	}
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
