package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

type policyParkOwner struct {
	PrincipalID        seam.OpaqueID              `json:"principal_id"`
	Endpoint           seam.SurfaceEndpoint       `json:"endpoint"`
	OperationID        seam.OpaqueID              `json:"operation_id"`
	CommandID          seam.OpaqueID              `json:"command_id"`
	TraceID            seam.OpaqueID              `json:"trace_id"`
	ConversationID     seam.OpaqueID              `json:"conversation_id"`
	HeadID             seam.OpaqueID              `json:"head_id"`
	Generation         int                        `json:"generation"`
	StandingAgentID    seam.OpaqueID              `json:"standing_agent_id"`
	MessageID          seam.OpaqueID              `json:"message_id"`
	MessageGeneration  int                        `json:"message_generation"`
	ConfigRevision     seam.ConfigRevision        `json:"config_revision"`
	SelectedBinding    seam.BindingCoordinate     `json:"selected_binding"`
	SelectedRouteModel *seam.RouteModelCoordinate `json:"selected_route_model,omitempty"`
}

type policyParkDispatch struct {
	Accepted seam.Accepted
	Endpoint seam.SurfaceEndpoint
	Owner    policyParkOwner
}

func policyParkMalformed(cause string, err error) error {
	if err != nil {
		return seam.TypedError{Code: seam.CodeProtocolUnqualified, Phase: seam.PhaseValidation,
			Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever, Resumption: seam.ResumptionReconcileBeforeRetry,
			Presentation: seam.PresentationUserAction, Message: "The retained policy park source is malformed.",
			UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
	}
	return journalError(seam.CodeProtocolUnqualified, cause, "The retained policy park source is malformed.")
}
