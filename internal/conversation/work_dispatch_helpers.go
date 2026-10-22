package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strconv"
	"time"
)

// persistDispatchAdmissionTx is shared by both ingress paths. The caller owns
// the writer and adds its ingress-specific authority before this common fence.
func (s *Store) persistDispatchAdmissionTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted, requireGUI bool) error {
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
	originJSON, err := json.Marshal(struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{cmd.Origin, cmd.Origin.Endpoint})
	if err != nil {
		return err
	}
	if s.configRevisionCheck != nil {
		revision, err := strconv.ParseUint(accepted.ConfigRevision.String(), 10, 64)
		if err != nil || revision == 0 {
			return journalError(seam.CodeConfigInvalid, "config_revision_missing", "The accepted configuration revision is unavailable.")
		}
		if err := s.configRevisionCheck(ctx, tx, revision); err != nil {
			return err
		}
	}
	if requireGUI {
		if _, err := validateAttachmentTx(ctx, tx, cmd.Origin.AttachmentCoordinate); err != nil {
			return err
		}
	}
	head, err := coordinateTx(ctx, tx, cmd.ConversationID)
	if err != nil {
		return err
	}
	if head.StandingAgentID != cmd.StandingAgentID {
		return journalError(seam.CodeGenerationStale, "conversation_owner_mismatch", "The conversation does not belong to the selected standing agent.")
	}
	if head.HeadID != cmd.ConversationHeadID || head.Generation != cmd.ExpectedConversationGeneration {
		return journalError(seam.CodeGenerationStale, "stale_admission_head", "The conversation head changed before durable admission.")
	}
	if err := fenceAcceptedWorkspaceTx(ctx, tx, cmd, accepted); err != nil {
		return err
	}
	var existing string
	err = tx.QueryRow(ctx, `SELECT operation_id FROM dispatch_intents WHERE command_id=?
		UNION ALL SELECT operation_id FROM operations WHERE command_id=?
		UNION ALL SELECT operation_id FROM conversation_actions WHERE command_id=? LIMIT 1`, cmd.CommandID, cmd.CommandID, cmd.CommandID).Scan(&existing)
	if err == nil {
		return journalError(seam.CodeConversationActionConflict, "command_already_admitted", "This command was already admitted; inspect its existing operation instead of resending.")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	err = tx.QueryRow(ctx, `SELECT operation_id FROM dispatch_intents WHERE conversation_id=? AND active=1`, cmd.ConversationID).Scan(&existing)
	if err == nil {
		return journalError(seam.CodeConversationBusy, "durable_conversation_reserved", "A reply is still being settled for this conversation.")
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if requireGUI {
		if err := s.consumeNativeCatalogRefreshTx(ctx, tx, cmd, accepted); err != nil {
			return err
		}
	}
	if err := s.admitBrowserAnswerForwardTx(ctx, tx, cmd, accepted); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at)
		VALUES(?,?,?,?,?,?,?,?,'accepted',1,?)`, accepted.OperationID, cmd.CommandID, cmd.ConversationID, cmd.ConversationHeadID,
		cmd.ExpectedConversationGeneration, string(commandJSON), string(acceptedJSON), string(originJSON), accepted.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err = appendFrameTx(ctx, tx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID},
		OperationID: accepted.OperationID, SchemaVersion: seam.SchemaAccepted, EventKey: "accepted", Payload: acceptedJSON, CreatedAt: accepted.CreatedAt})
	if err != nil {
		return err
	}
	changedTitle, err := setPendingInputTitleTx(ctx, tx, cmd.ConversationID, dispatchTitleInput(cmd))
	if err != nil {
		return err
	}
	if changedTitle {
		if err = bumpCatalogRevisionTx(ctx, tx); err != nil {
			return err
		}
	}
	if accepted.SelectedRouteModel != nil {
		if requireGUI {
			revision, _, err := saveRouteModelChoiceTx(ctx, tx, cmd.ConversationID, accepted.SelectedRouteModel.RouteModelIntent)
			if err != nil {
				return err
			}
			s.log.Info("conversation.model_choice.set", "module", "conversation", "command_id", cmd.CommandID,
				"conversation_id", cmd.ConversationID, "account_id", accepted.SelectedRouteModel.AccountID,
				"route_instance_id", accepted.SelectedRouteModel.RouteInstanceID,
				"vendor_model_id", accepted.SelectedRouteModel.VendorModelID, "revision", revision, "prior_revision", revision-1)
		} else if err := s.seedAcceptedWorkRouteModelChoiceTx(ctx, tx, cmd, accepted); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedAcceptedWorkRouteModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, cmd seam.SendCommand, accepted seam.Accepted) error {
	if cmd.Origin == nil || cmd.Origin.Work == nil || accepted.SelectedRouteModel == nil {
		return nil
	}
	choice := accepted.SelectedRouteModel.RouteModelIntent
	if !choice.SelectionComplete() {
		return nil
	}
	var raw string
	err := tx.QueryRow(ctx, `SELECT choice_json FROM conversation_model_choices WHERE conversation_id=?`, cmd.ConversationID).Scan(&raw)
	if err == nil {
		var saved seam.RouteModelIntent
		if json.Unmarshal([]byte(raw), &saved) == nil && saved.SelectionComplete() {
			return nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	revision, _, err := saveRouteModelChoiceTx(ctx, tx, cmd.ConversationID, choice)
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
