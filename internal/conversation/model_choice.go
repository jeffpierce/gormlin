package conversation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
var _ seam.ConversationModelDefaultStore = (*Store)(nil)

func (s *Store) SetConversationAgentPreferenceReader(reader seam.ConversationAgentPreferenceReader) {
	s.modelAgentPreferenceReader = reader
}

func (s *Store) ReadConversationModelDefault(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationModelDefault, error) {
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ConversationModelDefault{}, err
	}
	out := seam.ConversationModelDefault{PrincipalID: endpoint.PrincipalID, Source: "none"}
	choice, err := s.loadModelDefault()
	if err != nil {
		return out, err
	}
	if choice != nil {
		out.RouteModel, out.Source = choice, "global_default"
	}
	return out, nil
}

func (s *Store) SetConversationModelDefault(ctx context.Context, cmd seam.SetConversationModelDefaultCommand) (result seam.ConversationModelDefault, err error) {
	defer func() {
		if err != nil {
			s.logModelChoiceCommandFailure(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, 0, err)
		}
	}()
	if field := missingRouteModelField(cmd.RouteModel); field != "" {
		return result, catalogError(seam.CodeConfigInvalid, "model_default_missing_"+field, fmt.Sprintf("The selected model is missing %s.", field))
	}
	if cmd.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A model choice requires a command identity.")
	}
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return result, err
	}
	if err = s.saveModelDefault(cmd.RouteModel); err != nil {
		return result, err
	}
	result = seam.ConversationModelDefault{PrincipalID: cmd.Endpoint.PrincipalID, RouteModel: routeModelIntentPointer(cmd.RouteModel), Source: "global_default"}
	s.logModelChoiceCommand(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, 0, false)
	return result, nil
}

func (s *Store) ReadConversationModelChoice(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	if agentPreference == nil {
		agentPreference = s.readAgentModelPreference(ctx, endpoint, conversationID)
	}
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	if _, err := coordinateTx(ctx, nil, conversationID); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	return readModelChoiceTx(ctx, nil, endpoint.PrincipalID, conversationID, agentPreference, s.log)
}

// readModelChoiceTx resolves the conversation's model by precedence: its own
// saved fact line, the agent preference, the settings default, then the route
// last used from this GUI.
func readModelChoiceTx(ctx context.Context, _ *ledger.ReadTx, principalID, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent, log *slog.Logger) (seam.ConversationModelChoice, error) {
	out := seam.ConversationModelChoice{ConversationID: conversationID, Source: "none"}
	saved, found, err := loadConversationChoice(ctx, conversationID)
	if err != nil {
		return out, err
	}
	if found {
		out.Effort, out.EffortOverride, out.Revision = saved.effort, saved.effort, saved.revision
		if saved.route != nil && saved.route.SelectionComplete() {
			out.RouteModel, out.Source = saved.route, "saved"
			return out, nil
		}
	}
	if agentPreference != nil && agentPreference.SelectionComplete() {
		out.RouteModel, out.Source = agentPreference, "agent_preference"
		return out, nil
	}
	if choice := cachedModelDefault(); choice != nil {
		out.RouteModel, out.Source = choice, "global_default"
		return out, nil
	}
	choice, err := lastUsedRouteModelTx(ctx, nil, principalID, log)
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
		return result, catalogError(seam.CodeConfigInvalid, "model_choice_missing_"+field, fmt.Sprintf("The selected model is missing %s.", field))
	}
	if cmd.CommandID == "" {
		return result, catalogError(seam.CodeConversationActionConflict, "command_missing", "A model choice requires a command identity.")
	}
	if err = requireEndpointTx(ctx, nil, cmd.Endpoint); err != nil {
		return result, err
	}
	attachment, err := validateAttachmentTx(ctx, nil, seam.AttachmentCoordinate{Endpoint: cmd.Endpoint, AttachmentID: cmd.AttachmentID,
		AttachmentRevision: cmd.ExpectedAttachmentRevision, ConversationID: cmd.ConversationID})
	if err != nil {
		return result, err
	}
	if _, err = coordinateTx(ctx, nil, attachment.ConversationID); err != nil {
		return result, err
	}
	revision, effort, err := saveRouteModelChoiceTx(ctx, nil, cmd.ConversationID, cmd.RouteModel)
	if err != nil {
		return result, err
	}
	result = seam.ConversationModelChoice{ConversationID: cmd.ConversationID, RouteModel: routeModelIntentPointer(cmd.RouteModel),
		Effort: effort, EffortOverride: effort, Revision: revision, Source: "saved"}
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

// saveModelChoiceTx writes the conversation's model-choice fact line and returns
// its in-memory revision (a compare counter, not a durable one).
func saveModelChoiceTx(ctx context.Context, _ *ledger.WriteTx, conversationID seam.OpaqueID, choice seam.RouteModelIntent, effort string) (int64, error) {
	prior, _, err := loadConversationChoice(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	next := liveModelChoice{route: routeModelIntentPointer(choice), effort: effort, revision: prior.revision + 1}
	return next.revision, storeConversationChoice(ctx, conversationID, next)
}

// conversationEffortOverrideTx reads the independent Chat effort override.
// Route-memory writes use it so remembering an admitted model cannot silently
// reset the effort tier.
func conversationEffortOverrideTx(ctx context.Context, _ *ledger.WriteTx, conversationID seam.OpaqueID) (string, error) {
	saved, _, err := loadConversationChoice(ctx, conversationID)
	return saved.effort, err
}

func saveRouteModelChoiceTx(ctx context.Context, tx *ledger.WriteTx, conversationID seam.OpaqueID, choice seam.RouteModelIntent) (int64, string, error) {
	effort, err := conversationEffortOverrideTx(ctx, tx, conversationID)
	if err != nil {
		return 0, "", err
	}
	revision, err := saveModelChoiceTx(ctx, tx, conversationID, choice, effort)
	return revision, effort, err
}
