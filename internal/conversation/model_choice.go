package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
var _ seam.ConversationModelDefaultStore = (*Store)(nil)

func (s *Store) SetConversationAgentPreferenceReader(reader seam.ConversationAgentPreferenceReader) {
	s.modelAgentPreferenceReader = reader
}

func (s *Store) ReadConversationModelDefault(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationModelDefault, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	defer tx.Close()
	if err := requireEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	out := seam.ConversationModelDefault{PrincipalID: endpoint.PrincipalID, Source: "none"}
	var raw string
	err = tx.QueryRow(ctx, `SELECT route_model_json,revision FROM model_choice_defaults WHERE principal_id=?`, endpoint.PrincipalID).Scan(&raw, &out.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	var choice seam.RouteModelIntent
	if json.Unmarshal([]byte(raw), &choice) == nil && choice.SelectionComplete() {
		out.RouteModel, out.Source = &choice, "global_default"
	}
	return out, nil
}

func (s *Store) SetConversationModelDefault(ctx context.Context, cmd seam.SetConversationModelDefaultCommand) (result seam.ConversationModelDefault, err error) {
	defer func() {
		if err != nil {
			s.logModelChoiceCommandFailure(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, result.Revision, err)
		}
	}()
	if field := missingRouteModelField(cmd.RouteModel); field != "" {
		return seam.ConversationModelDefault{}, catalogError(seam.CodeConfigInvalid, "model_default_missing_"+field, fmt.Sprintf("The selected model is missing %s.", field))
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	defer tx.Rollback()
	ack, replay, err := readModelChoiceCommandAck(ctx, tx, modelChoiceDefaultAction, cmd.CatalogActionOwner, modelChoiceScope{}, cmd.RouteModel)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	if replay {
		var result seam.ConversationModelDefault
		if err := json.Unmarshal([]byte(ack), &result); err != nil {
			return result, err
		}
		if err := tx.Commit(); err != nil {
			return seam.ConversationModelDefault{}, err
		}
		s.logModelChoiceCommand(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, result.Revision, true)
		return result, nil
	}
	if err := requireEndpointTx(ctx, tx, cmd.Endpoint); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	if err := rejectModelChoiceCommandCollision(ctx, tx, cmd.CommandID); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	raw, err := json.Marshal(cmd.RouteModel)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	priorRevision, err := modelDefaultRevisionTx(ctx, tx, cmd.Endpoint.PrincipalID)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_choice_defaults(principal_id,route_model_json,revision,updated_at) VALUES(?,?,1,?)
		ON CONFLICT(principal_id) DO UPDATE SET route_model_json=excluded.route_model_json,
		revision=model_choice_defaults.revision+1,updated_at=excluded.updated_at`,
		cmd.Endpoint.PrincipalID, string(raw), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	result = seam.ConversationModelDefault{PrincipalID: cmd.Endpoint.PrincipalID, RouteModel: routeModelIntentPointer(cmd.RouteModel),
		Revision: priorRevision + 1, Source: "global_default"}
	ackBytes, err := json.Marshal(result)
	if err != nil {
		return seam.ConversationModelDefault{}, err
	}
	if err := insertModelChoiceCommandAck(ctx, tx, modelChoiceDefaultAction, cmd.CatalogActionOwner, modelChoiceScope{}, cmd.RouteModel, ackBytes); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	if err := tx.Commit(); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	s.logModelChoiceCommand(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, result.Revision, false)
	return result, nil
}

func (s *Store) ReadConversationModelChoice(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	if agentPreference == nil {
		agentPreference = s.readAgentModelPreference(ctx, endpoint, conversationID)
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	defer tx.Close()
	if err := requireEndpointTx(ctx, tx, endpoint); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if _, err := coordinateTx(ctx, tx, conversationID); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	return readModelChoiceTx(ctx, tx, endpoint.PrincipalID, conversationID, agentPreference, s.log)
}

func readModelChoiceTx(ctx context.Context, tx *ledger.ReadTx, principalID, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent, log *slog.Logger) (seam.ConversationModelChoice, error) {
	out := seam.ConversationModelChoice{ConversationID: conversationID, Source: "none"}
	var raw string
	err := tx.QueryRow(ctx, `SELECT choice_json,effort,revision FROM conversation_model_choices WHERE conversation_id=?`, conversationID).Scan(&raw, &out.Effort, &out.Revision)
	if err == nil {
		out.EffortOverride = out.Effort
		var choice seam.RouteModelIntent
		if json.Unmarshal([]byte(raw), &choice) == nil && choice.SelectionComplete() {
			out.RouteModel, out.Source = &choice, "saved"
			return out, nil
		}
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if agentPreference != nil && agentPreference.SelectionComplete() {
		out.RouteModel, out.Source = agentPreference, "agent_preference"
		return out, nil
	}
	var defaultRaw string
	err = tx.QueryRow(ctx, `SELECT route_model_json,revision FROM model_choice_defaults WHERE principal_id=?`, principalID).Scan(&defaultRaw, &out.Revision)
	if err == nil {
		var choice seam.RouteModelIntent
		if json.Unmarshal([]byte(defaultRaw), &choice) == nil && choice.SelectionComplete() {
			out.RouteModel, out.Source = &choice, "global_default"
			return out, nil
		}
		out.Revision = 0
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	choice, err := lastUsedRouteModelTx(ctx, tx, principalID, log)
	if err != nil {
		return out, err
	}
	if choice != nil {
		out.RouteModel, out.Source = choice, "last_used"
	}
	return out, nil
}

func (s *Store) SetConversationModelChoice(ctx context.Context, cmd seam.SetConversationModelChoiceCommand) (result seam.ConversationModelChoice, err error) {
	defer func() {
		if err != nil {
			s.logModelChoiceCommandFailure(cmd.CommandID, modelChoiceConversationAction, cmd.Endpoint, cmd.ConversationID, cmd.RouteModel, result.Revision, err)
		}
	}()
	if field := missingRouteModelField(cmd.RouteModel); field != "" {
		return seam.ConversationModelChoice{}, catalogError(seam.CodeConfigInvalid, "model_choice_missing_"+field, fmt.Sprintf("The selected model is missing %s.", field))
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	defer tx.Rollback()
	scope := modelChoiceScope{conversationID: cmd.ConversationID, attachmentID: cmd.AttachmentID,
		attachmentRevision: cmd.ExpectedAttachmentRevision}
	ack, replay, err := readModelChoiceCommandAck(ctx, tx, modelChoiceConversationAction, cmd.CatalogActionOwner, scope, cmd.RouteModel)
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if replay {
		var result seam.ConversationModelChoice
		if err := json.Unmarshal([]byte(ack), &result); err != nil {
			return result, err
		}
		if err := tx.Commit(); err != nil {
			return seam.ConversationModelChoice{}, err
		}
		s.logModelChoiceCommand(cmd.CommandID, modelChoiceConversationAction, cmd.Endpoint, cmd.ConversationID, cmd.RouteModel, result.Revision, true)
		return result, nil
	}
	if err := rejectModelChoiceCommandCollision(ctx, tx, cmd.CommandID); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	attachment, err := validateAttachmentTx(ctx, tx, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID,
		AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if _, err := coordinateTx(ctx, tx, attachment.ConversationID); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	revision, effort, err := saveRouteModelChoiceTx(ctx, tx, cmd.ConversationID, cmd.RouteModel)
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	result = seam.ConversationModelChoice{ConversationID: cmd.ConversationID, RouteModel: routeModelIntentPointer(cmd.RouteModel),
		Effort: effort, EffortOverride: effort, Revision: revision, Source: "saved"}
	ackBytes, err := json.Marshal(result)
	if err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if err := insertModelChoiceCommandAck(ctx, tx, modelChoiceConversationAction, cmd.CatalogActionOwner, scope, cmd.RouteModel, ackBytes); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if err := tx.Commit(); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	s.logModelChoiceCommand(cmd.CommandID, modelChoiceConversationAction, cmd.Endpoint, cmd.ConversationID, cmd.RouteModel, result.Revision, false)
	return result, nil
}

func missingRouteModelField(choice seam.RouteModelIntent) string {
	switch {
	case choice.AccountID == "":
		return "account_id"
	case choice.RouteInstanceID == "":
		return "route_instance_id"
	case choice.RouteTypeID == "":
		return "route_type_id"
	case choice.CredentialReference == "":
		return "credential_reference_id"
	case choice.BillingLaneID == "":
		return "billing_lane_id"
	case choice.VendorModelID == "":
		return "vendor_model_id"
	case !choice.ExecutionMode.Valid():
		return "execution_mode"
	default:
		return ""
	}
}

func saveModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, choice seam.RouteModelIntent, effort string) (int64, error) {
	raw, err := json.Marshal(choice)
	if err != nil {
		return 0, err
	}
	var prior int64
	err = tx.QueryRow(ctx, `SELECT revision FROM conversation_model_choices WHERE conversation_id=?`, conversationID).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_model_choices(conversation_id,choice_json,effort,revision,updated_at)
		VALUES(?,?,?,1,?) ON CONFLICT(conversation_id) DO UPDATE SET choice_json=excluded.choice_json,
		effort=excluded.effort,revision=conversation_model_choices.revision+1,updated_at=excluded.updated_at`,
		conversationID, string(raw), effort, time.Now().UTC().Format(time.RFC3339Nano))
	return prior + 1, err
}

// conversationEffortOverrideTx reads the independent Chat override inside the
// caller's write transaction. Route-memory writes use it so remembering an
// admitted model cannot silently reset the effort tier.
func conversationEffortOverrideTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID) (string, error) {
	var effort string
	err := tx.QueryRow(ctx, `SELECT effort FROM conversation_model_choices WHERE conversation_id=?`, conversationID).Scan(&effort)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return effort, err
}

func saveRouteModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, choice seam.RouteModelIntent) (int64, string, error) {
	effort, err := conversationEffortOverrideTx(ctx, tx, conversationID)
	if err != nil {
		return 0, "", err
	}
	revision, err := saveModelChoiceTx(ctx, tx, conversationID, choice, effort)
	return revision, effort, err
}
