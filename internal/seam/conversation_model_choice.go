package seam

import "context"

const SchemaConversationModelChoice = "gormlin.conversation.model_choice.v1"

// ConversationEffortSource names the level of the chat -> agent -> Admin
// hierarchy that supplied the effective effort.
type ConversationEffortSource string

const (
	EffortSourceChat  ConversationEffortSource = "chat"
	EffortSourceAgent ConversationEffortSource = "agent"
	EffortSourceAdmin ConversationEffortSource = "admin"
)

// ConversationModelChoiceSource says where the next-message route came from.
type ConversationModelChoiceSource string

const (
	ModelChoiceSaved           ConversationModelChoiceSource = "saved"
	ModelChoiceAgentPreference ConversationModelChoiceSource = "agent_preference"
	ModelChoiceGlobalDefault   ConversationModelChoiceSource = "global_default"
	ModelChoiceNone            ConversationModelChoiceSource = "none"
)

// ConversationModelChoice is the host-owned next-message route selection.
// Source distinguishes an explicit saved pick from a projection of prior
// accepted work; neither value is a runtime lease.
type ConversationModelChoice struct {
	ConversationID OpaqueID                 `json:"conversation_id"`
	RouteModel     *RouteModelIntent        `json:"route_model"`
	Effort         string                   `json:"effort"`
	EffortOverride string                   `json:"effort_override"`
	EffortSource   ConversationEffortSource `json:"effort_source"`
	// InheritedEffort is the agent/Admin default with the chat override left
	// out. The composer needs it to apply ResolveConcreteEffort when the chat
	// override is not one of the model's levels.
	InheritedEffort       string                        `json:"inherited_effort"`
	InheritedEffortSource ConversationEffortSource      `json:"inherited_effort_source"`
	Revision              int64                         `json:"revision"`
	Source                ConversationModelChoiceSource `json:"source"`
	// WindowChoice is the conversation's own choice for a model with a price
	// line: "" (not chosen, the account's switch is the starting value),
	// "price_line" (compact before the line) or "full" (use the full window).
	WindowChoice string `json:"window_choice"`
}

// SetConversationWindowChoiceCommand sets the conversation's window choice;
// an empty WindowChoice returns it to not chosen.
type SetConversationWindowChoiceCommand struct {
	CatalogActionOwner
	AttachmentID       OpaqueID `json:"attachment_id"`
	AttachmentRevision int64    `json:"attachment_revision"`
	ConversationID     OpaqueID `json:"conversation_id"`
	WindowChoice       string   `json:"window_choice"`
}

// ConversationWindowChoiceStore keeps the conversation's window choice on the
// same fact line as its model choice, so it is restored, copied and pushed
// the same way.
type ConversationWindowChoiceStore interface {
	ReadConversationWindowChoice(context.Context, SurfaceEndpoint, OpaqueID) (string, error)
	SetConversationWindowChoice(context.Context, SetConversationWindowChoiceCommand) (ConversationModelChoice, error)
}

type SetConversationModelChoiceCommand struct {
	CatalogActionOwner
	AttachmentID       OpaqueID         `json:"attachment_id"`
	AttachmentRevision int64            `json:"attachment_revision"`
	ConversationID     OpaqueID         `json:"conversation_id"`
	RouteModel         RouteModelIntent `json:"route_model"`
}

type SetConversationModelEffortCommand struct {
	CatalogActionOwner
	AttachmentID       OpaqueID `json:"attachment_id"`
	AttachmentRevision int64    `json:"attachment_revision"`
	ConversationID     OpaqueID `json:"conversation_id"`
	Effort             string   `json:"effort"`
}

type ConversationModelChoiceStore interface {
	ReadConversationModelChoice(context.Context, SurfaceEndpoint, OpaqueID, *RouteModelIntent) (ConversationModelChoice, error)
	SetConversationModelChoice(context.Context, SetConversationModelChoiceCommand) (ConversationModelChoice, error)
	ReadConversationEffortOverride(context.Context, SurfaceEndpoint, OpaqueID) (string, error)
	SetConversationModelEffort(context.Context, SetConversationModelEffortCommand) (ConversationModelChoice, error)
}

// ConversationModelChoiceAttachmentValidator qualifies the exact live page
// coordinate before reading its choice. Mutation methods also fence the
// coordinate through their durable write.
type ConversationModelChoiceAttachmentValidator interface {
	ValidateModelChoiceAttachment(context.Context, AttachmentCoordinate) error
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
