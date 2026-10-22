package seam

import "context"

// ConversationModelChoice is the host-owned next-message route selection.
// Source distinguishes an explicit saved pick from a projection of prior
// accepted work; neither value is a runtime lease.
type ConversationModelChoice struct {
	ConversationID OpaqueID          `json:"conversation_id"`
	RouteModel     *RouteModelIntent `json:"route_model"`
	Effort         string            `json:"effort"`
	EffortOverride string            `json:"effort_override"`
	EffortSource   string            `json:"effort_source"`
	// InheritedEffort is the agent/Admin default with the chat override left
	// out. The composer needs it to apply ResolveConcreteEffort when the chat
	// override is not one of the model's levels.
	InheritedEffort       string `json:"inherited_effort"`
	InheritedEffortSource string `json:"inherited_effort_source"`
	Revision              int64  `json:"revision"`
	Source                string `json:"source"`
}

type SetConversationModelChoiceCommand struct {
	CatalogActionOwner
	AttachmentID               OpaqueID         `json:"attachment_id"`
	ExpectedAttachmentRevision int64            `json:"expected_attachment_revision"`
	ConversationID             OpaqueID         `json:"conversation_id"`
	RouteModel                 RouteModelIntent `json:"route_model"`
}

type SetConversationModelEffortCommand struct {
	CatalogActionOwner
	AttachmentID               OpaqueID `json:"attachment_id"`
	ExpectedAttachmentRevision int64    `json:"expected_attachment_revision"`
	ConversationID             OpaqueID `json:"conversation_id"`
	Effort                     string   `json:"effort"`
}

type ConversationModelChoiceStore interface {
	ReadConversationModelChoice(context.Context, SurfaceEndpoint, OpaqueID, *RouteModelIntent) (ConversationModelChoice, error)
	SetConversationModelChoice(context.Context, SetConversationModelChoiceCommand) (ConversationModelChoice, error)
	ReadConversationEffortOverride(context.Context, SurfaceEndpoint, OpaqueID) (string, error)
	SetConversationModelEffort(context.Context, SetConversationModelEffortCommand) (ConversationModelChoice, error)
}

type ConversationAgentPreferenceReader interface {
	ConversationAgentPreference(context.Context, SurfaceEndpoint, OpaqueID) (*RouteModelIntent, error)
}

type ConversationAgentEffortReader interface {
	ConversationAgentEffort(context.Context, SurfaceEndpoint, OpaqueID) (effort, thinkingLevel string, err error)
}

type ResolvedEffort struct {
	Value  string
	Source string
}

// ResolveEffort applies the chat -> agent -> Admin hierarchy. Empty means
// inherit; provider_default is nonempty and therefore remains an explicit pick.
func ResolveEffort(chatOverride, agentEffort, agentThinkingLevel, adminEffort string) ResolvedEffort {
	if chatOverride != "" {
		return ResolvedEffort{Value: chatOverride, Source: "chat"}
	}
	if agentEffort != "" {
		return ResolvedEffort{Value: agentEffort, Source: "agent"}
	}
	if agentThinkingLevel != "" {
		return ResolvedEffort{Value: agentThinkingLevel, Source: "agent"}
	}
	return ResolvedEffort{Value: adminEffort, Source: "admin"}
}
