// Package compatdialect is the one authoritative definition of the per-account
// dialect record for OpenAI-format hosts (RT-OPENAI-COMPAT-HTTP).
//
// Every field is declared (the operator or a preset stated it), observed (the
// operator-run probe saw it) or unknown. Unknown never gates or drops anything:
// a consumer that meets an unknown field sends the plain OpenAI Chat
// Completions shape and logs that it assumed.
package compatdialect

import "fmt"

type State string

const (
	Unknown  State = "unknown"
	Declared State = "declared"
	Observed State = "observed"
)

// Field is one dialect fact. Value is empty exactly when State is Unknown.
type Field struct {
	State State  `json:"state"`
	Value string `json:"value,omitempty"`
}

func (f Field) Known() bool { return f.State == Declared || f.State == Observed }

// Is reports whether the field is known and has this value.
func (f Field) Is(value string) bool { return f.Known() && f.Value == value }

func Declare(value string) Field { return Field{State: Declared, Value: value} }
func Observe(value string) Field { return Field{State: Observed, Value: value} }

// Dialect field names, as they appear in logs and the probe result.
const (
	FieldModelListing      = "model_listing"
	FieldToolCalling       = "tool_calling"
	FieldStreamUsage       = "stream_usage"
	FieldReasoningField    = "reasoning_field"
	FieldTokenLimitParam   = "token_limit_param"
	FieldRequireParameters = "require_parameters"
)

// Closed value vocabularies.
const (
	Supported   = "supported"
	Unsupported = "unsupported"

	// stream_usage: how usage arrives on a streamed reply.
	UsageRequestIncludeUsage = "include_usage" // send stream_options.include_usage, usage arrives in a final chunk
	UsageAlways              = "always"        // host sends usage without being asked
	UsageAbsent              = "absent"        // host sends none

	// reasoning_field: the delta/message key that carries reasoning text.
	ReasoningContent = "reasoning_content"
	Reasoning        = "reasoning"
	ReasoningNone    = "none"

	// token_limit_param: the request key that bounds output tokens.
	MaxTokens           = "max_tokens"
	MaxCompletionTokens = "max_completion_tokens"

	True  = "true"
	False = "false"
)

var vocabulary = map[string][]string{
	FieldModelListing:      {Supported, Unsupported},
	FieldToolCalling:       {Supported, Unsupported},
	FieldStreamUsage:       {UsageRequestIncludeUsage, UsageAlways, UsageAbsent},
	FieldReasoningField:    {ReasoningContent, Reasoning, ReasoningNone},
	FieldTokenLimitParam:   {MaxTokens, MaxCompletionTokens},
	FieldRequireParameters: {True, False},
}

// Dialect is the account's whole record. The zero value is all-unknown, which
// is a valid and fully usable state.
type Dialect struct {
	ModelListing      Field `json:"model_listing"`
	ToolCalling       Field `json:"tool_calling"`
	StreamUsage       Field `json:"stream_usage"`
	ReasoningField    Field `json:"reasoning_field"`
	TokenLimitParam   Field `json:"token_limit_param"`
	RequireParameters Field `json:"require_parameters"`
}

// Fields lists every field in a fixed order, for logs and the Admin view.
func (d Dialect) Fields() []NamedField {
	return []NamedField{
		{FieldModelListing, d.ModelListing}, {FieldToolCalling, d.ToolCalling},
		{FieldStreamUsage, d.StreamUsage}, {FieldReasoningField, d.ReasoningField},
		{FieldTokenLimitParam, d.TokenLimitParam}, {FieldRequireParameters, d.RequireParameters},
	}
}

type NamedField struct {
	Name  string
	Field Field
}

// Validate refuses a state/value pair outside the closed vocabulary. An empty
// State is read as Unknown by Normalize, never by Validate.
func (d Dialect) Validate() error {
	for _, nf := range d.Fields() {
		if err := validateField(nf.Name, nf.Field); err != nil {
			return err
		}
	}
	return nil
}

func validateField(name string, f Field) error {
	switch f.State {
	case Unknown:
		if f.Value != "" {
			return fmt.Errorf("dialect %s: an unknown field carries no value", name)
		}
		return nil
	case Declared, Observed:
		for _, allowed := range vocabulary[name] {
			if f.Value == allowed {
				return nil
			}
		}
		return fmt.Errorf("dialect %s: value %q is outside the vocabulary", name, f.Value)
	default:
		return fmt.Errorf("dialect %s: state %q is not declared, observed or unknown", name, f.State)
	}
}

// Normalize turns an absent state into Unknown so a stored record written
// before a field existed reads as "unknown" rather than as invalid.
func (d Dialect) Normalize() Dialect {
	fix := func(f Field) Field {
		if f.State == "" && f.Value == "" {
			f.State = Unknown
		}
		return f
	}
	d.ModelListing, d.ToolCalling, d.StreamUsage = fix(d.ModelListing), fix(d.ToolCalling), fix(d.StreamUsage)
	d.ReasoningField, d.TokenLimitParam, d.RequireParameters = fix(d.ReasoningField), fix(d.TokenLimitParam), fix(d.RequireParameters)
	return d
}

// MergeObserved overlays the probe's observations: an observed field replaces
// whatever was there, an unknown probe field leaves the existing field alone.
// A declared value the probe contradicts is still replaced; the caller logs
// both so the disagreement is visible.
func (d Dialect) MergeObserved(probe Dialect) Dialect {
	pick := func(old, seen Field) Field {
		if seen.State == Observed {
			return seen
		}
		return old
	}
	d.ModelListing = pick(d.ModelListing, probe.ModelListing)
	d.ToolCalling = pick(d.ToolCalling, probe.ToolCalling)
	d.StreamUsage = pick(d.StreamUsage, probe.StreamUsage)
	d.ReasoningField = pick(d.ReasoningField, probe.ReasoningField)
	d.TokenLimitParam = pick(d.TokenLimitParam, probe.TokenLimitParam)
	d.RequireParameters = pick(d.RequireParameters, probe.RequireParameters)
	return d
}
