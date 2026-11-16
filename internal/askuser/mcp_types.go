package askuser

// An MCP server can ask the person a question during one of the agent's tool
// calls. It uses the same question owner and card as the agent's own
// question; these types carry what only such a question has: the server's
// configured name, a form of typed fields, or a link to open.

// Outcomes of a question an MCP server asked. Submitted is the protocol's
// accept (the form was sent, or the person agreed to open the link),
// declined is its decline; dismissed and interrupted are its cancel.
const (
	OutcomeSubmitted Outcome = "submitted"
	OutcomeDeclined  Outcome = "declined"
)

// Bounds on server-supplied text. Server text is untrusted: the card shows it
// as plain text only, and a value over its bound is refused, never cut short
// where cutting would change what the person agrees to.
const (
	MaxMCPServerNameChars   = 128
	MaxFieldCount           = 32
	MaxFieldNameChars       = 128
	MaxFieldTitleChars      = 200
	MaxFieldDescriptionChar = 1000
	MaxFieldChoiceCount     = 100
	MaxFieldChoiceChars     = 200
	MaxFieldTextBytes       = 8192
	MaxMCPURLChars          = 4096
)

// FieldKind is one of the field kinds an MCP form elicitation may request.
type FieldKind string

const (
	FieldText    FieldKind = "text"
	FieldNumber  FieldKind = "number"
	FieldInteger FieldKind = "integer"
	FieldBoolean FieldKind = "boolean"
	// FieldChoice picks exactly one of Choices; FieldChoices picks any number.
	FieldChoice  FieldKind = "choice"
	FieldChoices FieldKind = "choices"
)

// FieldChoiceOption is one selectable value; Label is what the person reads.
type FieldChoiceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// FieldValue holds one field's value; exactly the member for the field's kind
// is set (Number for number and integer, Choices for both choice kinds).
type FieldValue struct {
	Text    *string  `json:"text,omitempty"`
	Number  *float64 `json:"number,omitempty"`
	Bool    *bool    `json:"bool,omitempty"`
	Choices []string `json:"choices,omitempty"`
}

// Field is one input of an MCP form. Format is a text field's declared
// format (email, uri, date or date-time) when the server named one.
type Field struct {
	Name        string              `json:"name"`
	Title       string              `json:"title,omitempty"`
	Description string              `json:"description,omitempty"`
	Kind        FieldKind           `json:"kind"`
	Required    bool                `json:"required,omitempty"`
	Format      string              `json:"format,omitempty"`
	MinLength   *int                `json:"min_length,omitempty"`
	MaxLength   *int                `json:"max_length,omitempty"`
	Minimum     *float64            `json:"minimum,omitempty"`
	Maximum     *float64            `json:"maximum,omitempty"`
	MinItems    *int                `json:"min_items,omitempty"`
	MaxItems    *int                `json:"max_items,omitempty"`
	Choices     []FieldChoiceOption `json:"choices,omitempty"`
	Default     *FieldValue         `json:"default,omitempty"`
}

// MCPRequest is the question an MCP server asks. URL set means the server
// wants the person to open a link; otherwise Fields is its form, which may be
// empty when the server only wants a yes or no.
type MCPRequest struct {
	Server  string
	Message string
	Fields  []Field
	URL     string
	// Check validates a submitted form against the server's own schema before
	// the answer is accepted, so the person can correct it. Nil checks only
	// what Fields states.
	Check func(map[string]FieldValue) error
}
