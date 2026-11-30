package usage

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// admitEval holds the policy fields of one admission pass. beginAttempt runs
// a pass again when money evidence, rules or authorization change while it
// prices (errMoneyAdmissionChanged), and a later pass can take a branch that
// sets fewer fields than an earlier one: a time rule removed between passes
// leaves no limit, period or elapsed time to record. Writing each pass
// straight to the unit would leave the earlier pass's values on the event
// beside the final pass's outcome. Each pass records here instead, and only
// the last pass is copied to the unit when admission ends. What describes the
// retries themselves (money_recaptures, money_recapture_reason,
// authorization_recaptures) is still written to the unit directly.
type admitEval struct {
	fields []admitField
	counts []admitCount
}

type admitField struct {
	key   string
	value any
}

type admitCount struct {
	name string
	n    int64
}

// admitRecorder is what the record* helpers write to: the current pass's
// admitEval, or the unit itself outside admission.
type admitRecorder interface {
	Set(key string, value any)
	Count(name string, delta int64)
}

type admitEvalKey struct{}

func withAdmitEval(ctx context.Context) (context.Context, *admitEval) {
	e := &admitEval{}
	return context.WithValue(ctx, admitEvalKey{}, e), e
}

func admitRecorderFrom(ctx context.Context) admitRecorder {
	if e, ok := ctx.Value(admitEvalKey{}).(*admitEval); ok && e != nil {
		return e
	}
	return diag.UnitFrom(ctx)
}

func (e *admitEval) Set(key string, value any) {
	for i := range e.fields {
		if e.fields[i].key == key {
			e.fields[i].value = value
			return
		}
	}
	e.fields = append(e.fields, admitField{key, value})
}

func (e *admitEval) Count(name string, delta int64) {
	for i := range e.counts {
		if e.counts[i].name == name {
			e.counts[i].n += delta
			return
		}
	}
	e.counts = append(e.counts, admitCount{name, delta})
}

// apply copies the pass onto the unit. A nil pass (admission ended before
// its first pass) copies nothing.
func (e *admitEval) apply(unit *diag.Unit) {
	if e == nil {
		return
	}
	for _, f := range e.fields {
		unit.Set(f.key, f.value)
	}
	for _, c := range e.counts {
		unit.Count(c.name, c.n)
	}
}
