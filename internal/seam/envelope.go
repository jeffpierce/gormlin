package seam

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// Envelope is the common causal and diagnostic wrapper of
// operation-envelope.v1.md:9-16. Every persisted command, event, and receipt
// in this package embeds it, so operation_id, trace_id, and the causal object
// travel with every seam crossing and nothing is dropped on the floor.
//
// CONTRACT CONTRADICTION, reported not reconciled: wire-contract.v1.md:36
// describes the causal object as including config_revision and created_at,
// while operation-envelope.v1.md:14-15 places both on the envelope and
// operation-envelope.v1.md:20-33 omits them from the causal object. This
// package follows operation-envelope.v1.md, which is the document the wire
// contract's own causal row defers to ("See operation-envelope.v1.md"), and
// which the F01 brief enumerates field by field. Because every record embeds
// Envelope, both fields appear at the top level of every marshalled record.
//
// The outer envelope is not a provider session: provider identifiers stay in
// ProviderSession and BindingCoordinate (operation-envelope.v1.md:18).
type Envelope struct {
	// Delivery is populated only after the canonical frame is durable.
	Delivery *FrameCoordinate `json:"delivery,omitempty"`
	// SchemaVersion is the event-specific stable schema identifier. Each
	// record type sets it to its own Schema* constant from messages.go.
	SchemaVersion string `json:"schema_version"`
	// OperationID is one logical command attempt, minted before provider
	// dispatch. A retry or resumption attempt is a new operation_id.
	OperationID OpaqueID `json:"operation_id"`
	// TraceID is diagnostic correlation only. No secrets, no page body, no
	// arbitrary transcript content.
	TraceID OpaqueID `json:"trace_id"`
	Causal  Causal   `json:"causal"`
	// CreatedAt is the authority timestamp, never a provider timestamp. It
	// marshals as RFC3339 (operation-envelope.v1.md:13).
	CreatedAt time.Time `json:"created_at"`
	// ConfigRevision is the exact configuration revision read for route
	// selection.
	ConfigRevision ConfigRevision `json:"config_revision"`
	Actor          Actor          `json:"actor"`
	Redaction      Redaction      `json:"redaction"`
}

// Causal is the causal object of operation-envelope.v1.md:20-33.
//
// Genuinely nullable fields are pointers so that "absent" and "zero" stay
// distinguishable on the wire: sequence starts at 0, so a zero int cannot also
// mean "not a stream event", and route_generation is only present "when
// known". None of these fields carry omitempty: the contract requires the key
// to be present, with an explicit null when it does not apply.
//
// The causal object must not contain a credential, authorization header,
// token, raw response body, or arbitrary transcript (operation-envelope.v1.md:35).
// A provider request ID lives in Evidence and UnderlyingCause instead.
type Causal struct {
	// CausalID is the immutable identity of this envelope instance.
	CausalID OpaqueID `json:"causal_id"`
	// ParentOperationID is null for a root send. A cancellation is a child
	// operation whose parent is the target operation
	// (operation-envelope.v1.md:57).
	ParentOperationID *OpaqueID `json:"parent_operation_id"`
	CommandID         OpaqueID  `json:"command_id"`
	// StreamID is required for stream events and null elsewhere.
	StreamID *OpaqueID `json:"stream_id"`
	// Sequence is required for stream events and null elsewhere. It is scoped
	// to stream_id, not to conversation generation
	// (identity-coordinates.v1.md:55).
	Sequence           *int64   `json:"sequence"`
	ConversationID     OpaqueID `json:"conversation_id"`
	ConversationHeadID OpaqueID `json:"conversation_head_id"`
	MessageID          OpaqueID `json:"message_id"`
	MessageGeneration  int      `json:"message_generation"`
	// RouteInstanceID and RouteGeneration are the selected route coordinate
	// when known; both are null before routing has selected one.
	RouteInstanceID *OpaqueID `json:"route_instance_id"`
	RouteGeneration *int      `json:"route_generation"`
	// EmittedBy is one owner component name, e.g. a ModuleName from
	// modules.go.
	EmittedBy string `json:"emitted_by"`
	// Reason is a bounded, classification-safe reason string.
	Reason string `json:"reason"`
}

// Actor is the envelope actor enum (operation-envelope.v1.md:15).
type Actor string

const (
	ActorOperator      Actor = "operator"
	ActorStandingAgent Actor = "standing_agent"
	ActorScheduler     Actor = "scheduler"
	ActorSystem        Actor = "system"
)

// Valid reports whether a is one of the four contract actors.
func (a Actor) Valid() bool {
	switch a {
	case ActorOperator, ActorStandingAgent, ActorScheduler, ActorSystem:
		return true
	}
	return false
}

// Redaction is the envelope's required redaction object, which
// operation-envelope.v1.md:16 defines only by its meaning: it "States that
// secret and body fields were excluded from diagnostics."
//
// F01 PROPOSAL, not frozen contract names: the contract requires the object
// but does not name its fields. These three names are this seam's proposal.
// A leaf that needs a different shape must raise an amendment rather than
// diverge locally.
type Redaction struct {
	// SecretsExcluded asserts that no credential, token, authorization header,
	// or credential-file body reached this record.
	SecretsExcluded bool `json:"secrets_excluded"`
	// BodiesExcluded asserts that no raw response body, page body, or
	// arbitrary transcript content reached this record.
	BodiesExcluded bool `json:"bodies_excluded"`
	// Policy optionally names the redaction policy that was applied.
	Policy string `json:"policy,omitempty"`
}

// StandardRedaction is the assertion every F01 record makes: secrets and
// bodies were excluded. It is stated, never inferred, so a record that failed
// to redact cannot claim it did by accident of a zero value.
func StandardRedaction() Redaction {
	return Redaction{SecretsExcluded: true, BodiesExcluded: true}
}

// ConfigRevision carries the envelope's config_revision, which
// operation-envelope.v1.md:14 types as "opaque string or integer".
//
// It preserves whichever form the configuration authority minted, byte for
// byte, instead of narrowing the contract to one of the two permitted types.
// The zero value marshals as null and reports IsZero, so a record that never
// read a configuration revision cannot present one.
type ConfigRevision struct {
	raw json.RawMessage
}

// ConfigRevisionString builds a string-form config_revision.
func ConfigRevisionString(s string) ConfigRevision {
	b, err := json.Marshal(s)
	if err != nil { // unreachable: a Go string always marshals
		panic(fmt.Sprintf("seam: config revision string is not encodable: %v", err))
	}
	return ConfigRevision{raw: b}
}

// ConfigRevisionInt builds an integer-form config_revision.
func ConfigRevisionInt(n int64) ConfigRevision {
	return ConfigRevision{raw: json.RawMessage(strconv.FormatInt(n, 10))}
}

// IsZero reports whether no configuration revision was recorded.
func (c ConfigRevision) IsZero() bool { return len(c.raw) == 0 }

// String renders the revision for logs and diagnostics: the unquoted text for
// a string revision, the decimal digits for an integer one, and "" when none
// was recorded.
func (c ConfigRevision) String() string {
	if len(c.raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(c.raw, &s); err == nil {
		return s
	}
	return string(c.raw)
}

// MarshalJSON emits the exact token the revision was built from.
func (c ConfigRevision) MarshalJSON() ([]byte, error) {
	if len(c.raw) == 0 {
		return []byte("null"), nil
	}
	return bytes.Clone(c.raw), nil
}

// UnmarshalJSON accepts a JSON string, a JSON number, or null, and refuses
// anything else rather than coercing it.
func (c *ConfigRevision) UnmarshalJSON(b []byte) error {
	tok := bytes.TrimSpace(b)
	switch {
	case len(tok) == 0 || bytes.Equal(tok, []byte("null")):
		c.raw = nil
		return nil
	case tok[0] == '"':
		var s string
		if err := json.Unmarshal(tok, &s); err != nil {
			return fmt.Errorf("seam: config_revision string: %w", err)
		}
	default:
		var n json.Number
		if err := json.Unmarshal(tok, &n); err != nil {
			return fmt.Errorf("seam: config_revision must be a string or an integer: %w", err)
		}
	}
	c.raw = bytes.Clone(tok)
	return nil
}
