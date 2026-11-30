package dag

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDiagnosticUnitCauseKeepsTheCause(t *testing.T) {
	inner := errors.New("disk full at /jobs/dag/run.json")
	c := diagnosticUnitCause(seam.PhaseCommit, fmt.Errorf("save run: %w", inner))
	if c.Source != "go" || c.Type != "*fmt.wrapError" || c.Detail != "save run: disk full at /jobs/dag/run.json" ||
		c.Phase != seam.PhaseCommit || len(c.Chain) != 1 || c.Chain[0] != inner.Error() {
		t.Fatalf("untyped cause flattened: %#v", c)
	}
	typedErr := invalid("run_missing", "The DAG run does not exist.")
	c = diagnosticUnitCause(seam.PhaseCommit, typedErr)
	if c.Code != seam.CodeDAGInvalid || c.Type != "run_missing" || c.Phase != seam.PhaseValidation || len(c.Chain) != 0 {
		t.Fatalf("typed cause lost its contract or took the caller's phase: %#v", c)
	}
	wrapped := &runWriteDispositionError{RunID: "run", Cause: fmt.Errorf("envelope: %w", typedErr)}
	c = diagnosticUnitCause(seam.PhaseCommit, wrapped)
	if c.Code != seam.CodeDAGInvalid || len(c.Chain) == 0 || c.Chain[0] != wrapped.Error() {
		t.Fatalf("wrapper around a typed error was dropped: %#v", c)
	}
	c = diagnosticUnitCause(seam.PhaseReconciliation, fmt.Errorf("observe: %w", context.Canceled))
	if c.Source != "context" || c.Type != "canceled" || c.Code != seam.CodeCancelled || c.Detail == "" {
		t.Fatalf("cancellation cause: %#v", c)
	}
	if !diagnosticUnitCause(seam.PhaseCommit, nil).IsZero() {
		t.Fatal("nil error produced a cause")
	}
	if got := diagnosticCause(inner); got != "internal_failure" {
		t.Fatalf("the persisted reason code changed: %q", got)
	}
}

func TestUnitEndClassifiesDAGErrors(t *testing.T) {
	for _, c := range []struct {
		name    string
		err     error
		outcome seam.UnitOutcome
		effect  seam.EffectState
	}{
		{"unconfirmed write", &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("read back")}, seam.UnitOutcomeUnknown, seam.EffectUnknown},
		{"refused write", &runWriteDispositionError{RunID: "run", Cause: errors.New("envelope")}, seam.UnitOutcomeUnset, seam.EffectNone},
		{"cancelled", context.Canceled, seam.UnitOutcomeUnset, seam.EffectNone},
		{"contention", fmt.Errorf("admit: %w", jobfiles.ErrStoreBusy), seam.UnitOutcomeSuperseded, seam.EffectNone},
		{"held", held("admission_held", "held"), seam.UnitOutcomeHeld, seam.EffectNone},
		{"invalid", invalid("run_missing", "missing"), seam.UnitOutcomeRefused, seam.EffectNone},
		{"conflict", conflict("stale", "stale"), seam.UnitOutcomeRefused, seam.EffectNone},
		{"other", errors.New("boom"), seam.UnitOutcomeUnset, seam.EffectNone},
	} {
		if o, e := unitEnd(c.err); o != c.outcome || e != c.effect {
			t.Errorf("%s: outcome=%q effect=%q want %q %q", c.name, o, e, c.outcome, c.effect)
		}
	}
}

func TestTransitionsCollectorResetsAndIgnoresNil(t *testing.T) {
	var none *transitions
	none.add(transition{name: "x"})
	none.reset()
	rec := &transitions{}
	rec.add(transition{name: "first"})
	rec.reset()
	rec.add(transition{name: "second"})
	if len(rec.rows) != 1 || rec.rows[0].name != "second" {
		t.Fatalf("a rerun mutation kept an earlier pass's change: %#v", rec.rows)
	}
}

type captureHandler struct{ records *[]slog.Record }

func (captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	*h.records = append(*h.records, r.Clone())
	return nil
}
func (h captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h captureHandler) WithGroup(string) slog.Handler      { return h }

// A routine refusal of an ordered review step keeps its cause but is not an
// operator problem: refused at INFO, following the floor, not operator_actionable.
func TestReviewStepRefusalIsRoutine(t *testing.T) {
	var records []slog.Record
	log := slog.New(captureHandler{records: &records})
	err := invalid(causeNoHigherMember, "no higher member")
	func() {
		_, unit := startDAGUnit(context.Background(), log, unitReviewStep)
		defer unit.End(&err)
		defer settleUnitOnError(unit, seam.PhaseReconciliation, &err)
	}()
	if len(records) != 1 {
		t.Fatalf("events=%d want 1", len(records))
	}
	r := records[0]
	var text strings.Builder
	_ = slog.NewTextHandler(&text, nil).Handle(context.Background(), r)
	if unitAttr(r, seam.KeyOutcome) != "refused" || r.Level != slog.LevelInfo || !strings.Contains(text.String(), "cause.type="+causeNoHigherMember) ||
		strings.Contains(text.String(), "operator_actionable") {
		t.Fatalf("refused step event: %s", text.String())
	}
}

// Only a row marked actionable escalates: a held transition is INFO unless an
// operator has to act on it, then it is WARN and says so.
func TestTransitionActionableMark(t *testing.T) {
	var records []slog.Record
	log := slog.New(captureHandler{records: &records})
	writeTransitions(context.Background(), log, "run", []transition{
		{name: "worker_hold", held: true, task: "t1", cause: holdCause("operator_wait")},
		{name: "reviewer_hold", held: true, actionable: true, task: "t2", cause: holdCause("review_no_verdict")},
	})
	if len(records) != 2 {
		t.Fatalf("events=%d want 2", len(records))
	}
	plain, marked := records[0], records[1]
	if plain.Level != slog.LevelInfo || unitAttr(plain, "operator_actionable") != "" {
		t.Fatalf("unmarked hold escalated: level=%v", plain.Level)
	}
	if marked.Level != slog.LevelWarn || unitAttr(marked, "operator_actionable") != "true" || unitAttr(marked, seam.KeyOutcome) != "held" {
		t.Fatalf("marked hold: level=%v outcome=%q", marked.Level, unitAttr(marked, seam.KeyOutcome))
	}
}
