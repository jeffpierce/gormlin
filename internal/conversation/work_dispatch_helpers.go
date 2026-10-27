package conversation

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// persistDispatchAdmissionTx is shared by both ingress paths. The caller owns
// the writer and adds its ingress-specific authority before this common fence.
func (s *Store) persistDispatchAdmissionTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted, requireGUI bool) error {
	if cmd.Origin == nil || (requireGUI && cmd.Origin.Kind != "local-gui") || cmd.CommandID == "" || accepted.OperationID == "" {
		return journalError(seam.CodeAttachmentStale, "missing_origin", "A live conversation attachment is required.")
	}
	if cmd.BrowserAnswerForward != nil && (!requireGUI || cmd.Origin.Kind != "local-gui") {
		return journalError(seam.CodeAttachmentStale, "forward_non_gui", "Browser answer forwarding is available only from a live GUI attachment.")
	}
	if cmd.Origin.ConversationID != cmd.ConversationID || accepted.ConversationID != cmd.ConversationID ||
		accepted.CommandID != cmd.CommandID || accepted.State != seam.AcceptanceAccepted {
		return journalError(seam.CodeProtocolUnqualified, "acceptance_coordinate_mismatch", "Accepted coordinates do not match the command.")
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
		if err := s.configRevisionCheck(ctx, nil, revision); err != nil {
			return err
		}
	}
	if requireGUI {
		if _, err := validateAttachmentTx(ctx, nil, cmd.Origin.AttachmentCoordinate); err != nil {
			return err
		}
	}
	head, err := coordinateTx(ctx, nil, cmd.ConversationID)
	if err != nil {
		return err
	}
	if head.StandingAgentID != cmd.StandingAgentID {
		return journalError(seam.CodeGenerationStale, "conversation_owner_mismatch", "The conversation does not belong to the selected standing agent.")
	}
	if head.HeadID != cmd.ConversationHeadID || head.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeGenerationStale, "stale_admission_head", "The conversation head changed before durable admission.")
	}
	if err := fenceAcceptedWorkspaceTx(ctx, nil, cmd, accepted); err != nil {
		return err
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
		if err := s.consumeNativeCatalogRefreshTx(ctx, nil, cmd, accepted); err != nil {
			return err
		}
	}
	if err := s.admitBrowserAnswerForwardTx(ctx, nil, cmd, accepted); err != nil {
		return err
	}
	if err := joinAdmitDispatch(ctx, cmd, accepted, *cmd.Origin, cmd.Origin.Endpoint); err != nil {
		return err
	}
	_, err = appendFrameTx(ctx, nil, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: accepted.OperationID, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: acceptedJSON, CreatedAt: accepted.CreatedAt})
	if err != nil {
		return err
	}
	changedTitle, err := setPendingInputTitleTx(ctx, nil, cmd.ConversationID, dispatchTitleInput(cmd))
	if err != nil {
		return err
	}
	if changedTitle {
		if err = bumpCatalogRevisionTx(ctx, nil); err != nil {
			return err
		}
	}
	if accepted.SelectedRouteModel != nil {
		if requireGUI {
			revision, _, err := saveRouteModelChoiceTx(ctx, nil, cmd.ConversationID, accepted.SelectedRouteModel.RouteModelIntent)
			if err != nil {
				return err
			}
			s.log.Info("conversation.model_choice.set", "module", "conversation", "command_id", cmd.CommandID,
				"conversation_id", cmd.ConversationID, "account_id", accepted.SelectedRouteModel.AccountID,
				"route_instance_id", accepted.SelectedRouteModel.RouteInstanceID,
				"vendor_model_id", accepted.SelectedRouteModel.VendorModelID, "revision", revision, "prior_revision", revision-1)
		} else if err := s.seedAcceptedWorkRouteModelChoiceTx(ctx, nil, cmd, accepted); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedAcceptedWorkRouteModelChoiceTx(ctx context.Context, _ *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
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
	revision, _, err := saveRouteModelChoiceTx(ctx, nil, cmd.ConversationID, choice)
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
