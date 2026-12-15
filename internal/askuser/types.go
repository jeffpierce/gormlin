package askuser

import "github.com/jeffpierce/gormlin/internal/seam"

// Request character limits match JSON Schema's maxLength semantics. Typed
// answers intentionally retain their separate byte limit in validation.go.
const (
	MaxQuestionCharacters     = 4096
	MaxOptionLabelCharacters  = 80
	MaxOptionDescriptionChars = 240
	MaxSuggestedAnswerChars   = 1024
)

// Schema names of the question routes. The bridge registers them; the
// generated TypeScript wire layer exports the same strings.
const (
	SchemaAskUserPending = "gormlin.ask_user.pending.v1"
	SchemaAskUserAnswer  = "gormlin.ask_user.answer.v1"
)

// Outcome is how a question ended. A page answer is selected, typed or
// dismissed; interrupted is the host closing a question no one answered.
type Outcome string

const (
	OutcomeSelected    Outcome = "selected"
	OutcomeTyped       Outcome = "typed"
	OutcomeDismissed   Outcome = "dismissed"
	OutcomeInterrupted Outcome = "interrupted"
)

// PendingReply answers the pending-question read.
type PendingReply struct {
	Questions []Question `json:"questions"`
}

type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type Request struct {
	Question string   `json:"question"`
	Options  []Option `json:"options"`
	// FreeformOnly means the caller supplied no selectable options and expects
	// the operator to type a response. It is independent of suggested_answer.
	FreeformOnly    bool   `json:"freeform_only,omitempty"`
	Multiple        bool   `json:"multiple,omitempty"`
	SuggestedAnswer string `json:"suggested_answer,omitempty"`
}

type Identity struct {
	ConversationID seam.OpaqueID
	OperationID    seam.OpaqueID
	ToolCallID     string
}

type Question struct {
	ID             seam.OpaqueID `json:"question_id"`
	ConversationID seam.OpaqueID `json:"conversation_id"`
	OperationID    seam.OpaqueID `json:"operation_id"`
	ToolCallID     string        `json:"tool_call_id"`
	Question       string        `json:"question"`
	ExactEffect    string        `json:"exact_effect,omitempty"`
	Options        []Option      `json:"options"`
	FreeformOnly   bool          `json:"freeform_only,omitempty"`
	Secret         bool          `json:"secret,omitempty"`
	Multiple       bool          `json:"multiple"`
	Suggested      string        `json:"suggested_answer,omitempty"`
	CreatedAt      string        `json:"created_at"`
	// MCPServer is the configured name of the MCP server asking; empty for the
	// agent's own question. Such a question has no Options: it carries Form
	// (possibly empty), or URL when the server wants a link opened.
	MCPServer string  `json:"mcp_server,omitempty"`
	Form      []Field `json:"form,omitempty"`
	URL       string  `json:"url,omitempty"`
}

type Answer struct {
	QuestionID seam.OpaqueID `json:"question_id"`
	CommandID  seam.OpaqueID `json:"command_id"`
	Outcome    Outcome       `json:"outcome"`
	Selected   []int         `json:"selected,omitempty"`
	Text       string        `json:"text,omitempty"`
	// Values is a submitted MCP form, keyed by field name.
	Values map[string]FieldValue `json:"values,omitempty"`
}

type Reply struct {
	QuestionID seam.OpaqueID         `json:"question_id"`
	CommandID  seam.OpaqueID         `json:"command_id,omitempty"`
	Outcome    Outcome               `json:"outcome"`
	Selected   []int                 `json:"selected,omitempty"`
	Labels     []string              `json:"labels,omitempty"`
	Text       string                `json:"text,omitempty"`
	Values     map[string]FieldValue `json:"values,omitempty"`
}
