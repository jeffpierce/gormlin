package workexecution

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A send that fails ends in one work.send unit event that is written even
// under a WARN floor, keeps the stage the enrollment hold reports, and keeps
// the authority's typed error for the caller.
func TestFailedWorkSendWritesOneUnitEventAboveTheFloor(t *testing.T) {
	var out bytes.Buffer
	e := &Executor{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})), store: &conversation.Store{}}
	command := seam.WorkDispatchCommand{CommandID: "cmd-1", WorkOriginID: "origin-1", Target: seam.ConversationCoordinate{ConversationID: "conv-1"}}
	err := e.sendWork(context.Background(), nil, "origin-1", command, plannedWorkSend)
	if errorStage(err) != "build_work_dispatch" {
		t.Fatalf("stage = %q (err %v)", errorStage(err), err)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("the authority's typed error was lost: %T %v", err, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one record, got %d:\n%s", len(lines), out.String())
	}
	for _, want := range []string{"msg=unit.end", "unit_kind=work.send", "outcome=failed", "effect_state=none",
		"path=planned", "stage=build_work_dispatch", "command_id=cmd-1", "work_origin_id=origin-1", "cause.code=" + string(typed.Code)} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("event lacks %q: %s", want, lines[0])
		}
	}
}

// A send whose refusal the authority could not record returns the rejected
// envelope beside the error: the event keeps the envelope's ids, its state and
// its rejection, and the error that ended the call stays the cause.
func TestFailedSendKeepsTheReturnedEnvelope(t *testing.T) {
	send := func(accepted seam.Accepted) string {
		var out bytes.Buffer
		log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn}))
		err := func() (err error) {
			_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
			defer unit.End(&err)
			unit.Set("stage", "send_work")
			err = errors.New("record work refusal: synthetic store failure")
			settleSendFailure(unit, accepted, err)
			return err
		}()
		if err == nil {
			t.Fatal("the error was dropped")
		}
		t.Logf("emitted: %s", strings.TrimSpace(out.String()))
		return out.String()
	}
	rejected := seam.Accepted{Envelope: seam.Envelope{OperationID: "op-synthetic-1", TraceID: "trace-synthetic-1"}, State: seam.AcceptanceRejected, MessageID: "msg-synthetic-1",
		Error: &seam.TypedError{Code: seam.CodeGenerationStale, Phase: "admission", Retryability: "retry_after_refresh"}}
	line := send(rejected)
	for _, want := range []string{"outcome=failed", "effect_state=unknown", "accepted_operation_id=op-synthetic-1", "accepted_trace_id=trace-synthetic-1",
		"accepted_state=rejected", "message_id=msg-synthetic-1", "rejection_code=" + string(seam.CodeGenerationStale), "rejection_phase=admission",
		"rejection_retryability=retry_after_refresh", "synthetic store failure"} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %q: %s", want, line)
		}
	}
	// With no envelope returned, nothing is invented.
	if line = send(seam.Accepted{}); strings.Contains(line, "accepted_operation_id") || strings.Contains(line, "rejection_code") {
		t.Fatalf("an empty envelope wrote envelope fields: %s", line)
	}
}

// qualifiedRefusal is a synthetic seam.UsageEffectRefusal: the usage owner's
// mark that a refusal came before any possible effect.
type qualifiedRefusal struct{ cause error }

func (e qualifiedRefusal) Error() string           { return e.cause.Error() }
func (e qualifiedRefusal) Unwrap() error           { return e.cause }
func (e qualifiedRefusal) NoEffectQualified() bool { return true }

// A child stopped before admission is a qualified pre-dispatch cancellation:
// cancelled with no effect, below the WARN floor, never an unknown-effect
// warning. An unqualified cancellation stays unknown.
func TestQualifiedPreDispatchCancelHasNoEffect(t *testing.T) {
	end := func(err error) string {
		var out bytes.Buffer
		log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
		func() {
			_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
			defer unit.End(&err)
			settleSendFailure(unit, seam.Accepted{}, err)
		}()
		t.Logf("emitted: %s", strings.TrimSpace(out.String()))
		return out.String()
	}
	cancelled := seam.TypedError{Code: seam.CodeCancelled, Message: "synthetic child stopped before admission"}
	line := end(fmt.Errorf("send work: %w", qualifiedRefusal{cause: cancelled}))
	for _, want := range []string{"level=INFO", "outcome=cancelled", "effect_state=none", "no_effect_qualified=true"} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %q: %s", want, line)
		}
	}
	line = end(fmt.Errorf("send work: %w", cancelled))
	if !strings.Contains(line, "effect_state=unknown") || strings.Contains(line, "no_effect_qualified") {
		t.Fatalf("an unqualified cancellation was read as no effect: %s", line)
	}
}

// stoppedChildAdmission stands in for a conversation work dispatch whose
// child was stopped before admission: Prepare returns the conversation
// store's refusal, built field for field as conversation/child_stop.go builds
// it, and no later method may run.
type stoppedChildAdmission struct{ t *testing.T }

func (stoppedChildAdmission) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (stoppedChildAdmission) Prepare(context.Context) (seam.SendCommand, *seam.Accepted, error) {
	return seam.SendCommand{}, nil, seam.TypedError{
		Code: seam.CodeCancelled, Phase: seam.PhaseCancellation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message:         "The child was stopped before provider admission.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_stopped_before_admission"},
	}
}
func (a stoppedChildAdmission) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	a.t.Fatal("dispatch began after a pre-admission stop")
	return nil, nil
}
func (a stoppedChildAdmission) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	a.t.Fatal("a decision was recorded after a pre-admission stop")
	return nil, nil, nil
}

// A child stopped before admission goes through the real message authority's
// SendWork, which returns Prepare's bare refusal, and ends cancelled with no
// effect at INFO: no unknown-effect warning, nothing at a WARN floor.
func TestPreAdmissionStopThroughSendWorkHasNoEffect(t *testing.T) {
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	for _, level := range []slog.Level{slog.LevelDebug, slog.LevelWarn} {
		var out bytes.Buffer
		e := &Executor{messages: msg, log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: level}))}
		err := func() (err error) {
			ctx, unit := diag.StartUnit(context.Background(), e.log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
			defer unit.End(&err)
			return e.sendAdmission(ctx, unit, stoppedChildAdmission{t: t}, plannedWorkSend)
		}()
		if errorStage(err) != "send_work" {
			t.Fatalf("stage = %q (err %v)", errorStage(err), err)
		}
		line := strings.TrimSpace(out.String())
		t.Logf("emitted at floor %v: %s", level, line)
		if level == slog.LevelWarn {
			if line != "" {
				t.Fatalf("a pre-admission stop wrote above the WARN floor: %s", line)
			}
			continue
		}
		for _, want := range []string{"level=INFO", "outcome=cancelled", "effect_state=none", "cause.code=ERR-CANCELLED",
			"cause.type=child_stopped_before_admission", "stopped_before_admission=true", "stage=send_work"} {
			if !strings.Contains(line, want) {
				t.Fatalf("event lacks %q: %s", want, line)
			}
		}
	}
}

// A fresh work refusal comes back only after the authority saved it as the
// command's admission decision, which governs later replay: refused, with the
// decision write committed and the refusal's cause kept.
func TestSavedWorkRefusalIsCommitted(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	func() {
		var err error
		_, unit := diag.StartUnit(context.Background(), log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
		defer unit.End(&err)
		refusal := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryNever, Message: "synthetic route refusal",
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "route_refused"}}
		settleSendAnswer(unit, seam.WorkSendResult{Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: "op-synthetic"}, State: seam.AcceptanceRejected, Error: &refusal}})
	}()
	line := strings.TrimSpace(out.String())
	t.Logf("emitted: %s", line)
	for _, want := range []string{"outcome=refused", "effect_state=committed", "decision_recorded=true", "cause.code=" + string(seam.CodeRouteUnavailable), "cause.type=route_refused"} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %q: %s", want, line)
		}
	}
}

// savedRefusalAdmission stands in for a conversation work dispatch whose
// command already has a saved refusal: Prepare returns it, and no later
// method may run.
type savedRefusalAdmission struct {
	t     *testing.T
	saved seam.Accepted
	// savesPending: Prepare finished saving the refusal, which an earlier
	// call left pending, as conversation/work_decision_pending.go does.
	savesPending bool
}

func (savedRefusalAdmission) MatchesStores(seam.MessageStore, seam.DispatchJournal) bool { return true }
func (a savedRefusalAdmission) Prepare(ctx context.Context) (seam.SendCommand, *seam.Accepted, error) {
	if a.savesPending {
		seam.NoteWorkDecisionSaved(ctx, seam.WorkAdmissionDecision{DecisionID: "decision-left-pending", Observation: a.saved})
	}
	return seam.SendCommand{}, &a.saved, nil
}
func (a savedRefusalAdmission) BeginWorkDispatch(context.Context, seam.SendCommand, seam.Accepted) (*seam.Accepted, error) {
	a.t.Fatal("dispatch began on a replayed refusal")
	return nil, nil
}
func (a savedRefusalAdmission) RecordWorkDecision(context.Context, seam.SendCommand, seam.Accepted, seam.Outcome) (*seam.WorkAdmissionDecision, *seam.Accepted, error) {
	a.t.Fatal("a decision was recorded on a replayed refusal")
	return nil, nil, nil
}

// A refusal the conversation store had already saved comes back through the
// real message authority's SendWork as a replay: still refused with its cause,
// but this send wrote nothing, so the effect is observed and no decision is
// said to be recorded.
func TestReplayedWorkRefusalWroteNothing(t *testing.T) {
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	var out bytes.Buffer
	e := &Executor{messages: msg, log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	refusal := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryNever, Message: "synthetic route refusal",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "route_refused"}}
	admission := savedRefusalAdmission{t: t, saved: seam.Accepted{Envelope: seam.Envelope{OperationID: "op-saved-earlier"}, State: seam.AcceptanceRejected, Error: &refusal}}
	err := func() (err error) {
		ctx, unit := diag.StartUnit(context.Background(), e.log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
		defer unit.End(&err)
		return e.sendAdmission(ctx, unit, admission, plannedWorkSend)
	}()
	if err != nil {
		t.Fatalf("sendAdmission: %v", err)
	}
	line := strings.TrimSpace(out.String())
	t.Logf("emitted: %s", line)
	for _, want := range []string{"outcome=refused", "effect_state=observed", "replayed=true", "accepted_operation_id=op-saved-earlier",
		"cause.code=" + string(seam.CodeRouteUnavailable), "cause.type=route_refused"} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %q: %s", want, line)
		}
	}
	if strings.Contains(line, "decision_recorded") || strings.Contains(line, "effect_state=committed") {
		t.Fatalf("a replay claimed a write: %s", line)
	}
}

// A refusal an earlier call left pending and this send finished saving comes
// back through the real SendWork as this send's write: refused, committed,
// decision_recorded=true and saved_pending_decision=true, never replayed.
func TestPendingRefusalThisSendSavedIsCommitted(t *testing.T) {
	msg := message.New(message.Config{})
	t.Cleanup(msg.Close)
	var out bytes.Buffer
	e := &Executor{messages: msg, log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	refusal := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Retryability: seam.RetryNever, Message: "synthetic route refusal",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/message", Type: "route_refused"}}
	admission := savedRefusalAdmission{t: t, savesPending: true, saved: seam.Accepted{Envelope: seam.Envelope{OperationID: "op-left-pending"}, State: seam.AcceptanceRejected, Error: &refusal}}
	err := func() (err error) {
		ctx, unit := diag.StartUnit(context.Background(), e.log, diag.UnitSpec{Kind: unitWorkSend, Module: "conversation"})
		defer unit.End(&err)
		return e.sendAdmission(ctx, unit, admission, plannedWorkSend)
	}()
	if err != nil {
		t.Fatalf("sendAdmission: %v", err)
	}
	line := strings.TrimSpace(out.String())
	t.Logf("emitted: %s", line)
	for _, want := range []string{"outcome=refused", "effect_state=committed", "decision_recorded=true", "saved_pending_decision=true", "cause.type=route_refused"} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %q: %s", want, line)
		}
	}
	if strings.Contains(line, "replayed=") {
		t.Fatalf("a pending decision this send saved was called a replay: %s", line)
	}
}
