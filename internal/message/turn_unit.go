package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// turnUnitKind is the unit_kind of a message turn's one canonical event: one
// diag unit.end record per operation, written after the turn's terminal
// commit or receipt (finalize), or where send refuses or replays without
// queueing anything. It replaces the turn's narrative lines (message:
// accepted, message.send.acceptance, message: committed, message: partial
// committed, message: receipt recorded, message: rejected at validation,
// message: send input unavailable): their facts are its fields.
const turnUnitKind = "message.turn"

// startTurn begins the turn unit for one send. Under a parent unit in ctx
// (nested work, such as a subagent's send from inside a tool call) the turn
// inherits the parent's trace; at a root diag mints a W3C trace-id. That trace
// is the operation's trace id on every record it writes (envelope, receipt,
// result, log lines), so the wire and the event agree.
func (a *Authority) startTurn(ctx context.Context, operationID seam.OpaqueID, cmd seam.SendCommand) (context.Context, *diag.Unit) {
	spec := diag.UnitSpec{Kind: turnUnitKind, Module: seam.ModuleMessage, OperationID: operationID}
	durable, fromWork := ctx.Value(workTraceParentKey{}).(workTraceParent)
	fromWork = fromWork && diag.UnitFrom(ctx) == nil // a live parent wins
	if fromWork {
		spec.TraceID = durable.traceID
	}
	ctx, turn := diag.StartUnit(ctx, a.log, spec)
	if fromWork && durable.parentUnitID != "" {
		// The admitting unit ended long ago, maybe in an earlier process, so
		// it is not in ctx; the foundation takes a parent only from ctx, so
		// its id travels as a field until UnitSpec can name a durable parent.
		turn.Set("spawn_parent_unit_id", durable.parentUnitID)
	}
	turn.Set("conversation_id", string(cmd.ConversationID))
	turn.Set("command_id", string(cmd.CommandID))
	turn.Set("standing_agent_id", string(cmd.StandingAgentID))
	turn.Set("message_id", string(cmd.MessageID))
	turn.Set("caller_head", string(cmd.ConversationHeadID))
	turn.Set("caller_generation", cmd.ExpectedConversationGeneration)
	if cmd.Origin != nil {
		turn.Set("origin_kind", cmd.Origin.Kind)
		if cmd.Origin.Work != nil {
			turn.Set("work_origin_id", string(cmd.Origin.Work.WorkOriginID))
		}
	}
	return ctx, turn
}

// startRestoredTurn begins the turn unit of a policy continuation restored
// after a restart. Its trace is the durable acceptance's, so the restored
// half of the turn correlates with the half that ran before the restart.
func (a *Authority) startRestoredTurn(ctx context.Context, job *dispatchJob, parkID seam.OpaqueID) {
	op := job.op
	_, turn := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: turnUnitKind, Module: seam.ModuleMessage,
		OperationID: op.operationID, TraceID: op.traceID})
	turn.Set("conversation_id", string(op.conversationID))
	turn.Set("command_id", string(op.commandID))
	turn.Set("restored", true)
	job.segmentAttemptBase = len(job.usageAttemptIDs)
	turn.Set("park_id", string(parkID))
	if start := job.dispatchStartedAt; start != nil && !start.IsZero() {
		turn.Set("original_dispatch_started_at", start.UTC().Format(time.RFC3339Nano))
	}
	op.turn = turn
}

// workTraceParent is the durable diagnostic parent of executor-sent work:
// the trace and unit that admitted it (a child spawned by a tool call).
type workTraceParent struct {
	traceID      seam.OpaqueID
	parentUnitID string
}

type workTraceParentKey struct{}

// withWorkTraceParent puts the admission's durable trace parent in ctx, when
// the admission keeps one, for startTurn. The work executor sends on its own
// context, so without this a spawned child's turns would start new traces.
func withWorkTraceParent(ctx context.Context, admission any) context.Context {
	source, ok := admission.(interface {
		WorkTraceParent(context.Context) (seam.OpaqueID, string, bool)
	})
	if !ok {
		return ctx
	}
	traceID, parentUnitID, found := source.WorkTraceParent(ctx)
	if !found || !diag.ValidTraceID(string(traceID)) {
		return ctx
	}
	return context.WithValue(ctx, workTraceParentKey{}, workTraceParent{traceID: traceID, parentUnitID: parentUnitID})
}

// noteSendDecision records send's admission decision on the turn: accepted
// (the turn goes on to dispatch), refused, or a replay of an earlier
// acceptance, which is a noop for this send. cause names why when the
// acceptance carries no typed error of its own. Only a refusal whose typed
// error asks for operator attention reaches Recent problems.
func noteSendDecision(turn *diag.Unit, accepted seam.Accepted, cause string) {
	switch {
	case cause == "same_command_replay" || cause == "work_decision_replay":
		turn.Set("decision", "replay")
		turn.Set("replay_of", cause)
		turn.Set("replay_operation_id", string(accepted.OperationID))
		turn.SetOutcome(seam.UnitOutcomeNoop)
		turn.SetEffect(seam.EffectNone)
	case accepted.State == seam.AcceptanceAccepted:
		turn.Set("decision", "accepted")
	default:
		turn.Set("decision", "refused")
		turn.SetOutcome(seam.UnitOutcomeRefused)
		turn.SetEffect(seam.EffectNone)
		if accepted.Error != nil {
			setTurnCause(turn, *accepted.Error)
			// A refusal is routine (INFO, under the floor) unless its typed
			// error already says an operator must act: a store or policy
			// read failed, a credential or route is missing.
			if accepted.Error.Presentation == seam.PresentationOperatorAttention {
				turn.MarkOperatorActionable()
			}
		} else if cause != "" {
			turn.SetCause(seam.Cause{Code: seam.Code(cause), Source: "internal/message"})
		}
	}
}

// setTurnCause records a typed error as the turn's cause. The closed reason
// code has no place in seam.Cause, so it travels as a field.
func setTurnCause(turn *diag.Unit, typed seam.TypedError) {
	turn.SetCause(seam.CauseFromTypedError(typed))
	if typed.UnderlyingCause.Reason != "" {
		turn.Set("cause_reason", typed.UnderlyingCause.Reason)
	}
}

// settleUnqueuedTurn closes a turn that send kept: nothing was queued, so no
// provider request or transcript write can have happened. A returned error
// beside a decided outcome (a refusal whose events failed to emit) is kept as
// fields; without a decided outcome diag derives one from the error.
func settleUnqueuedTurn(turn *diag.Unit, err error) {
	turn.SetEffect(seam.EffectNone)
	if err != nil {
		turn.Set("return_error_type", typedCauseType(err))
		turn.Set("return_error", err.Error())
	}
}

// unitOutcomeFor maps the wire outcome onto the unit vocabulary. Interrupted
// means nobody could confirm what the provider or the local commit did.
func unitOutcomeFor(outcome seam.Outcome, partial bool) seam.UnitOutcome {
	switch {
	case partial:
		return seam.UnitOutcomePartial
	case outcome == seam.OutcomeCompleted:
		return seam.UnitOutcomeCompleted
	case outcome == seam.OutcomeCancelled:
		return seam.UnitOutcomeCancelled
	case outcome == seam.OutcomeHeld:
		return seam.UnitOutcomeHeld
	case outcome == seam.OutcomeInterrupted:
		return seam.UnitOutcomeUnknown
	}
	return seam.UnitOutcomeFailed
}

// settleTurn names the turn's terminal outcome and cause and closes its
// queue and dispatch stages. finalize calls it, then defers End, so the turn's
// one event is written after the commit or receipt path settled its effect and
// terminal bookkeeping is done.
func settleTurn(job *dispatchJob, outcome seam.Outcome, failure *seam.TypedError, partial bool, now time.Time) {
	turn := job.op.turn
	turn.Set("wire_outcome", string(outcome))
	turn.Set("receipt_id", string(job.receiptID))
	turn.SetOutcome(unitOutcomeFor(outcome, partial))
	if failure != nil {
		setTurnCause(turn, *failure)
	}
	turn.Count("usage_attempts", int64(len(job.usageAttemptIDs)))
	addTurnRunStages(turn, job.queuedAt, job.pickedAt, now)
}

// addTurnRunStages closes the queue and dispatch stages on this process's own
// clock readings: queued, then picked by the scheduler, then terminal. A turn
// cancelled before it was picked spent all its time queued. A restored
// policy park is queued again on restore, so host downtime is in neither
// stage; its original dispatch start stays on the receipt and as a field.
func addTurnRunStages(turn *diag.Unit, queuedAt, pickedAt, now time.Time) {
	if queuedAt.IsZero() {
		return
	}
	if pickedAt.IsZero() || pickedAt.Before(queuedAt) {
		if now.After(queuedAt) {
			turn.AddStage("queue", now.Sub(queuedAt))
		}
		return
	}
	turn.AddStage("queue", pickedAt.Sub(queuedAt))
	if now.After(pickedAt) {
		turn.AddStage("dispatch", now.Sub(pickedAt))
	}
}

// noteReceipt records whether the non-completed turn's receipt was written.
// With no possible provider effect the turn changed nothing outside itself.
func noteReceipt(job *dispatchJob, recordErr error) {
	if !job.possibleProviderEffect {
		job.op.turn.SetEffect(seam.EffectNone)
	}
	job.op.turn.Set("receipt_recorded", recordErr == nil)
}

// dispatchParent is the context a turn's dispatch runs under: no deadline or
// values from the send that admitted it, but the turn unit, so every tool
// call, provider attempt or nested send it starts is a child of this turn.
func dispatchParent(job *dispatchJob) context.Context {
	return diag.ContextWithUnit(context.Background(), job.op.turn)
}

// noteAcceptedTurn records what admission bound the turn to, and closes its
// admission stage, once the job is on the dispatch queue.
func noteAcceptedTurn(job *dispatchJob, queueDepth int) {
	op, binding, turn := job.op, job.binding, job.op.turn
	turn.Set("model_binding_id", string(binding.ModelBindingID))
	turn.Set("account_id", string(binding.AccountID))
	turn.Set("route_instance_id", string(binding.RouteInstanceID))
	turn.Set("vendor_model_id", binding.VendorModelID)
	turn.Set("route_model_observation_id", routeModelObservationID(job.routeModel))
	turn.Set("queue_depth", queueDepth)
	turn.Set("accepted_config_revision", op.configRevision)
	turn.Set("workspace_root", op.workspaceRoot)
	turn.Set("workspace_source", op.workspaceSource)
	turn.Set("workspace_revision", op.workspaceRevision)
	if !job.queuedAt.IsZero() && !job.acceptedAt.IsZero() && job.queuedAt.After(job.acceptedAt) {
		turn.AddStage("admission", job.queuedAt.Sub(job.acceptedAt))
	}
}

// unsettledCause keeps the earlier admission's cause whole: its text in the
// detail and its kind first in the chain.
func unsettledCause(e *seam.WorkAdmissionUnsettledError) seam.Cause {
	c := seam.Cause{Source: "internal/message", Type: "work_admission_unsettled", Detail: e.Error()}
	if e.Cause != nil {
		c.Chain = []string{typedCauseType(e.Cause)}
	}
	return c
}

// endReservationRefusal writes the canonical turn event of a GUI command the
// store refused to reserve (a duplicate of an admitted command, or no live
// attachment) before send began. The command never got an operation, so the
// event has none; it changes nothing outside itself. A typed refusal is
// refused; any other error is the turn's failure.
func (a *Authority) endReservationRefusal(ctx context.Context, cmd seam.SendCommand, err error) {
	_, turn := a.startTurn(ctx, "", cmd)
	turn.Set("refusal_stage", "command_reservation")
	turn.SetEffect(seam.EffectNone)
	var typed seam.TypedError
	if errors.As(err, &typed) {
		noteSendDecision(turn, seam.Accepted{State: seam.AcceptanceRejected, Error: &typed}, "")
		turn.End(nil)
		return
	}
	turn.End(&err)
}

// endReleasedTurn ends the turn of retained work released at shutdown: the
// host stopped it before any provider work started, and its admission stays
// unresolved for the next start to settle.
func endReleasedTurn(turn *diag.Unit) {
	turn.Set("admission_unresolved", true)
	turn.SetOutcome(seam.UnitOutcomeCancelled)
	turn.SetEffect(seam.EffectNone)
	turn.SetCause(seam.Cause{Source: "internal/message", Type: "host_shutdown", Code: seam.CodeCancelled})
	turn.End(nil)
}
