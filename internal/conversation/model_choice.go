package conversation

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.ConversationModelChoiceStore = (*Store)(nil)
var _ seam.ConversationModelDefaultStore = (*Store)(nil)

func (s *Store) SetConversationAgentPreferenceReader(reader seam.ConversationAgentPreferenceReader) {
	s.modelAgentPreferenceReader = reader
}

func (s *Store) ReadConversationModelDefault(ctx context.Context, endpoint seam.SurfaceEndpoint) (seam.ConversationModelDefault, error) {
	out := seam.ConversationModelDefault{Source: "none"}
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
	if err = s.saveModelDefault(cmd.RouteModel); err != nil {
		return result, err
	}
	result = seam.ConversationModelDefault{RouteModel: routeModelIntentPointer(cmd.RouteModel), Source: "global_default"}
	s.logModelChoiceCommand(cmd.CommandID, modelChoiceDefaultAction, cmd.Endpoint, "", cmd.RouteModel, 0, false)
	return result, nil
}

func (s *Store) ReadConversationModelChoice(ctx context.Context, endpoint seam.SurfaceEndpoint, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent) (seam.ConversationModelChoice, error) {
	if agentPreference == nil {
		agentPreference = s.readAgentModelPreference(ctx, endpoint, conversationID)
	}
	if _, err := readCoordinate(ctx, conversationID); err != nil {
		return seam.ConversationModelChoice{}, err
	}
	return readModelChoice(ctx, conversationID, agentPreference, s.log)
}

// readModelChoice resolves the conversation's model by precedence: its own
// saved fact line, the agent preference, the settings default, then the route
// last used from this GUI.
func readModelChoice(ctx context.Context, conversationID seam.OpaqueID, agentPreference *seam.RouteModelIntent, log *slog.Logger) (seam.ConversationModelChoice, error) {
	out := seam.ConversationModelChoice{ConversationID: conversationID, Source: "none"}
	saved, found, err := loadConversationChoice(ctx, conversationID)
	if err != nil {
		return out, err
	}
	if found {
		out.Effort, out.EffortOverride, out.Revision = saved.effort, saved.effort, saved.revision
		out.WindowChoice = saved.window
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
	// ADR-0001 forbids "most recently used" as a selection algorithm: with no
	// saved, agent, or default selection the choice stays empty (source
	// "none") and the composer asks the operator to choose before sending.
	log.Info("conversation.model_choice.unselected", "module", "conversation", "conversation_id", conversationID, "reason", "no_saved_agent_or_default_selection")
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
	attachment, err := validateAttachment(ctx, cmd.AttachmentID)
	if err != nil {
		return result, err
	}
	if _, err = readCoordinate(ctx, attachment.ConversationID); err != nil {
		return result, err
	}
	revision, effort, err := saveRouteModelChoice(ctx, cmd.ConversationID, cmd.RouteModel)
	if err != nil {
		return result, err
	}
	result = seam.ConversationModelChoice{ConversationID: cmd.ConversationID, RouteModel: routeModelIntentPointer(cmd.RouteModel),
		Effort: effort, EffortOverride: effort, Revision: revision, Source: "saved"}
	if saved, _, loadErr := loadConversationChoice(ctx, cmd.ConversationID); loadErr == nil {
		result.WindowChoice = saved.window
	}
	s.logModelChoiceCommand(cmd.CommandID, modelChoiceConversationAction, cmd.Endpoint, cmd.ConversationID, cmd.RouteModel, result.Revision, false)
	return result, nil
}

func missingRouteModelField(choice seam.RouteModelIntent) string {
	if choice.IsPool() && !choice.IsAutoPool() {
		return "" // a pool reference names no account or model; the host picks a member per message
	}
	// Auto names the account route it stays on, and never a model.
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
	case choice.VendorModelID == "" && !choice.IsAutoPool():
		return "vendor_model_id"
	case !choice.ExecutionMode.Valid():
		return "execution_mode"
	default:
		return ""
	}
}

// saveModelChoice writes the conversation's model-choice fact line and returns
// its in-memory revision (a compare counter, not a durable one).
func saveModelChoice(ctx context.Context, conversationID seam.OpaqueID, choice seam.RouteModelIntent, effort string) (int64, error) {
	prior, _, err := loadConversationChoice(ctx, conversationID)
	if err != nil {
		return 0, err
	}
	next := liveModelChoice{route: routeModelIntentPointer(choice), effort: effort, window: prior.window, revision: prior.revision + 1}
	return next.revision, storeConversationChoice(ctx, conversationID, next)
}

// conversationEffortOverride reads the independent Chat effort override.
// Route-memory writes use it so remembering an admitted model cannot silently
// reset the effort tier.
func conversationEffortOverride(ctx context.Context, conversationID seam.OpaqueID) (string, error) {
	saved, _, err := loadConversationChoice(ctx, conversationID)
	return saved.effort, err
}

func saveRouteModelChoice(ctx context.Context, conversationID seam.OpaqueID, choice seam.RouteModelIntent) (int64, string, error) {
	effort, err := conversationEffortOverride(ctx, conversationID)
	if err != nil {
		return 0, "", err
	}
	revision, err := saveModelChoice(ctx, conversationID, choice, effort)
	return revision, effort, err
}
