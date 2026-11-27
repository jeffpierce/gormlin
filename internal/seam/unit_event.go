package seam

// The vocabulary of one canonical unit event: one wide record written once, at
// the END of a unit of work, by internal/diag (unit.go). A unit is one thing a
// person or a caller would ask "did it happen?" about: a message send, a tool
// call, a page dispatch. This file is data only; internal/diag owns emission,
// redaction and bounding.

// KeyOperationID is the one canonical record key for an operation identity.
// It is the key the unit event writes and the key new code uses.
//
// Two spellings were in use for the same identity: the literal
// "operation_id" (the majority, and the wire field name of
// Envelope.OperationID) and LogKeyOperationID's "op_id". diag's ring already
// reads both as one (diag/ring.go firstAttr). Legacy call sites are not
// migrated here; they move leaf by leaf.
const KeyOperationID = "operation_id"

// Canonical unit-event keys shared by producers and readers.
const (
	KeyTraceID      = "trace_id"
	KeyUnitID       = "unit_id"
	KeyParentUnitID = "parent_unit_id"
	KeyUnitKind     = "unit_kind"
	KeyOutcome      = "outcome"
	KeyEffectState  = "effect_state"
)

// UnitOutcome is how one unit of work ended. It is not the wire contract's
// Outcome (messages.go), which is a receipt state with its own values; the
// two are kept apart so neither vocabulary bends to fit the other.
type UnitOutcome string

const (
	// UnitOutcomeUnset is the zero value: the unit did not say. diag derives
	// one from the returned error at finish.
	UnitOutcomeUnset      UnitOutcome = ""
	UnitOutcomeCompleted  UnitOutcome = "completed"
	UnitOutcomeNoop       UnitOutcome = "noop"
	UnitOutcomeRefused    UnitOutcome = "refused"
	UnitOutcomeHeld       UnitOutcome = "held"
	UnitOutcomeCancelled  UnitOutcome = "cancelled"
	UnitOutcomeTimeout    UnitOutcome = "timeout"
	UnitOutcomeFailed     UnitOutcome = "failed"
	UnitOutcomePartial    UnitOutcome = "partial"
	UnitOutcomeSuperseded UnitOutcome = "superseded"
	UnitOutcomeUnknown    UnitOutcome = "unknown"
)

// Valid reports whether o is one of the ten named outcomes (not unset).
func (o UnitOutcome) Valid() bool {
	switch o {
	case UnitOutcomeCompleted, UnitOutcomeNoop, UnitOutcomeRefused, UnitOutcomeHeld,
		UnitOutcomeCancelled, UnitOutcomeTimeout, UnitOutcomeFailed, UnitOutcomePartial,
		UnitOutcomeSuperseded, UnitOutcomeUnknown:
		return true
	}
	return false
}

// MustRecord reports whether an event with this outcome is written whatever
// the log floor: a failure, or an end nobody can vouch for. Predictable ends
// (completed, noop, refused, held, cancelled, superseded) follow the floor;
// a producer escalates one that needs an operator with
// diag.Unit.MarkOperatorActionable.
func (o UnitOutcome) MustRecord() bool {
	switch o {
	case UnitOutcomeTimeout, UnitOutcomeFailed, UnitOutcomePartial, UnitOutcomeUnknown:
		return true
	}
	return false
}

// EffectState says whether the unit's outside effect happened. It is what
// an operator needs to decide whether a retry is safe.
type EffectState string

const (
	// EffectUnset is the zero value: the unit recorded nothing. diag resolves
	// it at finish to none for a clean end and unknown for any other end.
	EffectUnset EffectState = ""
	// EffectNone: no effect was attempted.
	EffectNone EffectState = "none"
	// EffectObserved: the effect was seen (a read, a probe) but nothing durable
	// was committed by this unit.
	EffectObserved EffectState = "observed"
	// EffectCommitted: the effect is durable and confirmed after the fact.
	EffectCommitted EffectState = "committed"
	// EffectUnknown: an effect may have started and nobody confirmed its end.
	EffectUnknown EffectState = "unknown"
)

// Valid reports whether e is one of the four named states (not unset).
func (e EffectState) Valid() bool {
	switch e {
	case EffectNone, EffectObserved, EffectCommitted, EffectUnknown:
		return true
	}
	return false
}

// Cause is the typed reason a unit did not complete cleanly. It is event
// data for the operator, never what a person is shown: Presentation stays on
// TypedError.
//
// Producers fill it without redacting; diag bounds Detail and each Chain entry
// and runs them through its credential redactor when it writes the event.
// seam cannot import diag, which is why the work happens there.
type Cause struct {
	Code         Code         `json:"code,omitempty"`
	Source       string       `json:"source,omitempty"`
	Type         string       `json:"type,omitempty"`
	Phase        Phase        `json:"phase,omitempty"`
	Retryability Retryability `json:"retryability,omitempty"`
	Detail       string       `json:"detail,omitempty"`
	Chain        []string     `json:"chain,omitempty"`
}

// IsZero reports whether c carries nothing.
func (c Cause) IsZero() bool {
	return c.Code == "" && c.Source == "" && c.Type == "" && c.Phase == "" &&
		c.Retryability == "" && c.Detail == "" && len(c.Chain) == 0
}

// CauseFromTypedError projects the wire contract's typed error onto a unit
// cause. The chain is copied, so a later change to e cannot reach the event.
func CauseFromTypedError(e TypedError) Cause {
	detail := e.UnderlyingCause.Message
	if detail == "" {
		detail = e.Message
	}
	return Cause{
		Code:         e.Code,
		Source:       e.UnderlyingCause.Source,
		Type:         e.UnderlyingCause.Type,
		Phase:        e.Phase,
		Retryability: e.Retryability,
		Detail:       detail,
		Chain:        append([]string(nil), e.UnderlyingCause.CauseChain...),
	}
}
