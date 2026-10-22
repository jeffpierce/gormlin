// WIRE SHAPE (frozen for F01; the page leaf frontend/src/bridge/schemas.ts mirrors this text verbatim): one JSON object per web message: {"kind": "command"|"event"|"query"|"reply", "schema_version": string, "correlation_id": string, "payload": object}. The shell's PageChannel.PostToPage(kind, payload) already wraps as {kind, payload}: the bridge passes kind = one of the four words and payload = {schema_version, correlation_id, payload:<inner>}; inbound OnPageMessage(kind, raw) delivers the same split.

package bridge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxRawMessageBytes bounds ordinary messages; rawMessageLimit qualifies the
// exact Palace memory mutation schema for retained large-record editing.
const MaxRawMessageBytes = 1 << 20

// Kind is the transport lane carried by PageChannel's separate kind argument.
type Kind string

const (
	KindCommand Kind = "command"
	KindEvent   Kind = "event"
	KindQuery   Kind = "query"
	KindReply   Kind = "reply"
)

// Valid reports whether k is one of the four bridge lanes.
func (k Kind) Valid() bool {
	switch k {
	case KindCommand, KindEvent, KindQuery, KindReply:
		return true
	default:
		return false
	}
}

// Envelope is the bridge's common web-message shape. Kind is supplied
// separately by PageChannel at the shell boundary; the other fields are the
// payload that travels alongside it.
type Envelope struct {
	Kind          Kind            `json:"kind"`
	SchemaVersion string          `json:"schema_version"`
	CorrelationID string          `json:"correlation_id"`
	Payload       json.RawMessage `json:"payload"`
}

// DecodeError is a typed refusal of an untrusted bridge message.
type DecodeError struct {
	Field  string
	Reason string
	Size   int
	Limit  int
	Cause  error
}

func (e *DecodeError) Error() string {
	if e == nil {
		return "bridge: decode error"
	}
	if e.Field == "" {
		return "bridge: decode: " + e.Reason
	}
	return "bridge: decode " + e.Field + ": " + e.Reason
}

func (e *DecodeError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Decode validates the shell-split bridge payload and attaches the supplied
// kind. It does not decide whether the schema is known; callers use
// KnownSchema so an unknown version can become a bridge error reply.
func Decode(kind string, raw json.RawMessage) (Envelope, error) {
	if limit := rawMessageLimit(kind, raw); len(raw) > limit {
		return Envelope{}, &DecodeError{
			Field:  "raw",
			Reason: fmt.Sprintf("message size %d exceeds limit %d", len(raw), limit),
			Size:   len(raw),
			Limit:  limit,
		}
	}

	k := Kind(kind)
	if !k.Valid() {
		return Envelope{}, &DecodeError{Field: "kind", Reason: "must be command, event, query, or reply"}
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Envelope{}, &DecodeError{Field: "envelope", Reason: "must be a JSON object"}
	}

	var body struct {
		SchemaVersion string          `json:"schema_version"`
		CorrelationID string          `json:"correlation_id"`
		Payload       json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(trimmed, &body); err != nil {
		return Envelope{}, &DecodeError{Field: "envelope", Reason: "must be valid JSON", Cause: err}
	}
	if strings.TrimSpace(body.SchemaVersion) == "" {
		return Envelope{}, &DecodeError{Field: "schema_version", Reason: "must not be empty"}
	}
	if strings.TrimSpace(body.CorrelationID) == "" {
		return Envelope{}, &DecodeError{Field: "correlation_id", Reason: "must not be empty"}
	}

	payload := body.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	} else {
		payload = bytes.TrimSpace(payload)
		if len(payload) == 0 || payload[0] != '{' {
			return Envelope{}, &DecodeError{Field: "payload", Reason: "must be a JSON object"}
		}
		payload = bytes.Clone(payload)
	}

	return Envelope{
		Kind:          k,
		SchemaVersion: body.SchemaVersion,
		CorrelationID: body.CorrelationID,
		Payload:       payload,
	}, nil
}

// CodeBridgeUnknownSchema aliases the F01 amendment code declared in
// internal/seam/errors.go beside CodeAdmissionQueueFull: phase validation,
// retryable=false. The seam declaration is the single authority; this alias
// only keeps the bridge's local spelling stable for its own callers.
const CodeBridgeUnknownSchema = seam.CodeBridgeUnknownSchema

// UnknownSchemaError classifies a schema that decoded correctly but is not
// registered for its bridge lane.
func UnknownSchemaError(env Envelope) seam.TypedError {
	return seam.TypedError{
		Code:         CodeBridgeUnknownSchema,
		Phase:        seam.PhaseValidation,
		Retryability: seam.RetryNever,
		Fallback:     seam.FallbackNever,
		Resumption:   seam.ResumptionNone,
		Presentation: seam.PresentationPolicyHold,
		CauseType:    seam.RefusalUnknownSchema,
		Message:      "bridge received an unknown schema_version for this kind",
		UnderlyingCause: seam.UnderlyingCause{
			Source:  "internal/bridge",
			Type:    "unknown_schema",
			Message: fmt.Sprintf("kind=%q schema_version=%q", env.Kind, env.SchemaVersion),
		},
	}
}

type outboundPayload struct {
	SchemaVersion string `json:"schema_version"`
	CorrelationID string `json:"correlation_id"`
	Inner         any    `json:"payload"`
}

type bridgeErrorPayload struct {
	Code    seam.Code `json:"code"`
	Message string    `json:"message"`
	// CauseType is the additive optional refusal classification of the
	// 2026-09-21 wire-contract amendment. It is a closed seam.RefusalCause or
	// absent; Wire() drops anything unregistered so the field can never become
	// free text at this boundary.
	CauseType         seam.RefusalCause `json:"cause_type,omitempty"`
	CorrelationID     string            `json:"correlation_id"`
	SchemaVersionSeen string            `json:"schema_version_seen"`
	KindSeen          Kind              `json:"kind_seen"`
}

// errorPayload keeps the classified error available to in-package bridge
// routing while its Payload field is the compact bridge.error wire body.
type errorPayload struct {
	SchemaVersion string             `json:"schema_version"`
	CorrelationID string             `json:"correlation_id"`
	Payload       bridgeErrorPayload `json:"payload"`
	Error         seam.TypedError    `json:"-"`
}

// ErrorReply builds the reply payload expected by PageChannel.PostToPage for
// an error that could not be delivered through the normal message route. It
// classifies nothing: use ErrorReplyCause where the caller knows the refusal.
func ErrorReply(correlationID string, code seam.Code, msg string, seen Envelope) (kind string, payload any) {
	return ErrorReplyCause(correlationID, code, msg, seam.RefusalUnclassified, seen)
}

// ErrorReplyCause is ErrorReply plus the additive cause_type of the 2026-09-21
// refusal-vocabulary amendment. cause is copied only when it is a registered
// seam.RefusalCause; an unregistered or empty value is omitted from the wire,
// and the consumer then falls back to code.
func ErrorReplyCause(correlationID string, code seam.Code, msg string, cause seam.RefusalCause, seen Envelope) (kind string, payload any) {
	wire := cause.Wire()
	return string(KindReply), errorPayload{
		SchemaVersion: SchemaBridgeError,
		CorrelationID: correlationID,
		Payload: bridgeErrorPayload{
			Code:              code,
			Message:           msg,
			CauseType:         wire,
			CorrelationID:     correlationID,
			SchemaVersionSeen: seen.SchemaVersion,
			KindSeen:          seen.Kind,
		},
		Error: seam.TypedError{Code: code, Message: msg, CauseType: wire},
	}
}

// Outbound returns the shell's (kind, payload) pair. The shell adds kind to
// its own outer string envelope; payload is therefore deliberately the bridge
// fields only, not an Envelope containing a second kind field.
func Outbound(kind Kind, schema, correlationID string, inner any) (string, any) {
	if inner == nil {
		inner = struct{}{}
	}
	return string(kind), outboundPayload{
		SchemaVersion: schema,
		CorrelationID: correlationID,
		Inner:         inner,
	}
}
