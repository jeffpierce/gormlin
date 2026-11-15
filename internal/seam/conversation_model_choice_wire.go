package seam

// ModelChoiceAction names what a model-choice request does. The page sends
// reads as queries and writes as commands; the router rejects a mismatch.
type ModelChoiceAction string

const (
	ModelChoiceRead       ModelChoiceAction = "read"
	ModelChoiceReadDef    ModelChoiceAction = "read_default"
	ModelChoiceSet        ModelChoiceAction = "set"
	ModelChoiceSetDefault ModelChoiceAction = "set_default"
	ModelChoiceSetEffort  ModelChoiceAction = "set_effort"
	ModelChoiceSetWindow  ModelChoiceAction = "set_window"
)

// ConversationModelChoiceRequest is the one request shape of the model-choice
// surface (conversation picks and the principal default). Fields not used by
// the action are omitted by the page.
type ConversationModelChoiceRequest struct {
	Action             ModelChoiceAction `json:"action"`
	CommandID          OpaqueID          `json:"command_id,omitempty"`
	AttachmentID       OpaqueID          `json:"attachment_id,omitempty"`
	AttachmentRevision int64             `json:"attachment_revision,omitempty"`
	ConversationID     OpaqueID          `json:"conversation_id,omitempty"`
	RouteModel         *RouteModelIntent `json:"route_model,omitempty"`
	Effort             string            `json:"effort,omitempty"`
	// WindowChoice is used by set_window: "price_line", "full", or omitted
	// to return the conversation to not chosen.
	WindowChoice string `json:"window_choice,omitempty"`
}

// ConversationModelChoiceReply carries exactly one of ModelChoice (conversation
// actions) or ModelDefault (the principal default actions).
type ConversationModelChoiceReply struct {
	SchemaVersion string                    `json:"schema_version"`
	CommandID     OpaqueID                  `json:"command_id"`
	ModelChoice   *ConversationModelChoice  `json:"model_choice,omitempty"`
	ModelDefault  *ConversationModelDefault `json:"model_default,omitempty"`
}
