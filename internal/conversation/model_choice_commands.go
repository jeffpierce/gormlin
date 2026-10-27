package conversation

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	modelChoiceConversationAction = "conversation-model-choice-set"
	modelChoiceDefaultAction      = "principal-model-choice-default-set"
)

func routeModelIntentPointer(choice seam.RouteModelIntent) *seam.RouteModelIntent {
	copy := choice
	return &copy
}

func (s *Store) logModelChoiceCommand(commandID seam.OpaqueID, action string, endpoint seam.SurfaceEndpoint,
	conversationID seam.OpaqueID, choice seam.RouteModelIntent, revision int64, replay bool) {
	s.log.Info("conversation.model_choice.command", "module", "conversation", "command_id", commandID,
		"action", action, "principal_id", endpoint.PrincipalID, "endpoint_id", endpoint.EndpointID,
		"conversation_id", conversationID, "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"billing_lane_id", choice.BillingLaneID, "vendor_model_id", choice.VendorModelID,
		"revision", revision, "replay", replay)
}

func (s *Store) logModelChoiceCommandFailure(commandID seam.OpaqueID, action string, endpoint seam.SurfaceEndpoint,
	conversationID seam.OpaqueID, choice seam.RouteModelIntent, revision int64, err error) {
	code, cause := seam.CodeProtocolUnqualified, "unclassified"
	var typed seam.TypedError
	if errors.As(err, &typed) {
		code = typed.Code
		if typed.UnderlyingCause.Type != "" {
			cause = typed.UnderlyingCause.Type
		} else {
			cause = string(typed.Code)
		}
	}
	fields := []any{"module", "conversation", "command_id", commandID, "action", action,
		"principal_id", endpoint.PrincipalID, "endpoint_id", endpoint.EndpointID,
		"conversation_id", conversationID, "account_id", choice.AccountID,
		"route_instance_id", choice.RouteInstanceID, "billing_lane_id", choice.BillingLaneID,
		"vendor_model_id", choice.VendorModelID, "code", code, "cause", cause}
	if revision > 0 {
		fields = append(fields, "revision", revision)
	}
	s.log.Warn("conversation.model_choice.command_failed", fields...)
}
