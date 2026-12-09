package tools

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// One tool call ends in exactly one canonical unit event (diag.StartUnit). Who
// writes it depends on the caller:
//
//   - internal/message's tool loop owns a "tool.call" unit, because the call
//     is not done until its tool.completed frame is retained. It marks ctx with
//     WithCallUnit before Run, so Run records onto that unit and starts none.
//   - native host tools own a "host_tool.call" unit the same way, so a call
//     stopped or rejected before the registry ends in the same kind of event.
//   - every other caller (tool faces) gets a "tool.run" unit that Run itself
//     starts and ends.
//
// Either way admission decisions, refusals and handler panics are fields and
// a typed cause on that one event, never lines of their own.

// UnitKindToolRun is the unit Run writes when no caller owns the call's unit.
const UnitKindToolRun = "tool.run"

type callUnitKey struct{}

// WithCallUnit tells Run that the unit in ctx (diag.UnitFrom) is the canonical
// unit for the call with this id and its owner will end it. Run then records
// its decisions on that unit and writes no event of its own.
func WithCallUnit(ctx context.Context, callID string) context.Context {
	return context.WithValue(ctx, callUnitKey{}, callID)
}

func callUnitOwned(ctx context.Context, callID string) bool {
	owner, ok := ctx.Value(callUnitKey{}).(string)
	return ok && owner == callID && diag.UnitFrom(ctx) != nil
}

// Run executes call.Name against its registered handler and always returns a
// ToolResult, never a dropped call: an unregistered name and a handler error
// both become ToolResult{IsError:true} carrying a text block, with
// ToolResult.Failure saying why. The returned error is reserved for a host-side
// fault Run itself cannot turn into a result (there is currently no such
// path); callers should still check it.
func (r *Registry) Run(ctx context.Context, call ToolCall) (result ToolResult, err error) {
	if callUnitOwned(ctx, call.ID) {
		return r.run(ctx, call)
	}
	ctx, unit := diag.StartUnit(ctx, slog.Default(), diag.UnitSpec{Kind: UnitKindToolRun,
		Module: seam.ModuleTools, OperationID: ExecutionContextFrom(ctx).OperationID})
	ctx = WithCallUnit(ctx, call.ID)
	defer unit.End(&err)
	result, err = r.run(ctx, call)
	RecordCall(unit, call, result)
	return result, err
}

// RecordCall writes a finished call's identity, outcome, effect and cause onto
// unit. The owner of a "tool.call" unit calls it once the result is in hand
// and may override the outcome afterwards (for example when the result could
// not be retained).
//
// The mapping keeps routine model-facing failures out of the problems list:
// a tool that answered the model with an error completed its round trip, and
// an ordinary refusal is the model's to work around, so both follow the floor
// at INFO with their cause. A refusal only the operator can clear is marked
// operator-actionable (WARN at every floor); timeouts, cancellations with an
// unconfirmed effect and host faults are written whatever the floor, as the
// unit vocabulary says (seam.UnitOutcome).
func RecordCall(unit *diag.Unit, call ToolCall, result ToolResult) {
	if unit == nil {
		return
	}
	family, action, _ := admissionPair(call)
	unit.Set("tool", call.Name)
	if call.ID != "" {
		unit.Set("tool_call_id", call.ID)
	}
	unit.Set("tool_family", family)
	unit.Set("tool_action", action)
	unit.Set("is_error", result.IsError)
	outcome, effect, cause := CallOutcome(call, result)
	unit.SetOutcome(outcome)
	unit.SetEffect(effect)
	if !cause.IsZero() {
		unit.SetCause(cause)
	}
	if result.Failure != nil && result.Failure.OperatorActionable {
		unit.MarkOperatorActionable()
	}
	if result.Failure != nil {
		unit.Set("failure_kind", string(result.Failure.Kind))
		if result.Failure.ReadPathClass != "" {
			unit.Set("read_path_class", result.Failure.ReadPathClass)
			unit.Set("read_rule", result.Failure.ReadRule)
			unit.Set("read_cause", result.Failure.ReadCause)
		}
		if w := result.Failure.Withheld; w != nil {
			code, typ := withheldFields(*w)
			unit.Set("response_withheld_code", code)
			unit.Set("response_withheld_type", typ)
		}
	} else if result.IsError {
		unit.Set("failure_kind", string(FailureTool))
	}
}

// CallOutcome maps a result onto the unit vocabulary. See RecordCall.
//
// A Failure the producer set wins over IsError, and its Effect over the one
// its Kind implies (Failure). The cause comes back scrubbed of credential
// forms (ScrubCause): it is bound for a unit event.
func CallOutcome(call ToolCall, result ToolResult) (seam.UnitOutcome, seam.EffectState, seam.Cause) {
	failure := result.Failure
	if failure == nil && !result.IsError {
		family, action, _ := admissionPair(call)
		if ActionClass(family, action) == ActionRead {
			return seam.UnitOutcomeCompleted, seam.EffectObserved, seam.Cause{}
		}
		return seam.UnitOutcomeCompleted, seam.EffectCommitted, seam.Cause{}
	}
	if failure == nil {
		failure = resultFailure(call.Name, result)
	}
	// The tool ran and answered the model with an error: the round trip
	// completed and the answer was observed. What the tool changed before it
	// failed is the tool's to say, in Effect and the cause.
	outcome, effect := seam.UnitOutcomeCompleted, seam.EffectObserved
	switch failure.Kind {
	case FailureRefused:
		outcome, effect = seam.UnitOutcomeRefused, seam.EffectNone
	case FailureCancelled:
		// Cancellation says nothing about rollback or the far side's state.
		outcome, effect = seam.UnitOutcomeCancelled, seam.EffectUnknown
	case FailureTimeout:
		outcome, effect = seam.UnitOutcomeTimeout, seam.EffectUnknown
	case FailureHost:
		outcome, effect = seam.UnitOutcomeFailed, seam.EffectUnknown
	}
	if failure.Effect != "" {
		effect = failure.Effect
	}
	return outcome, effect, ScrubCause(failure.Cause)
}
