package ollama

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepare runs the reads that shape the chat request: route status and model
// facts (qualifyDispatch), then the context window plan with its load probe.
// It is its own unit, a child of the attempt, so the window decision has room
// on its event; its event is written before /api/chat is sent.
//
// A refusal on positive evidence (the model runs elsewhere, cloud is off) is
// refused; an Ollama that could not be reached failed. Either way the attempt
// that called it records the same error as its preflight refusal.
func (a *Adapter) prepare(ctx context.Context, log *slog.Logger, req seam.DispatchRequest) (facts dispatchFacts, window contextWindowPlan, err error) {
	ctx, unit := diag.StartUnit(ctx, a.log, diag.UnitSpec{Kind: UnitKindPrepare})
	defer unit.End(&err)
	stop := unit.Stage("qualify")
	facts, err = a.qualifyDispatch(ctx, log, req.Credential)
	stop()
	if err != nil {
		if ctx.Err() != nil {
			return facts, window, ctx.Err()
		}
		setCause(unit, err, seam.PhaseRouting)
		if isTransportFailure(err) {
			unit.SetEffect(seam.EffectNone)
		} else {
			unit.SetOutcome(seam.UnitOutcomeRefused)
			unit.SetEffect(seam.EffectObserved)
		}
		return facts, window, err
	}
	stop = unit.Stage("context_window")
	window = a.planContextWindow(ctx, log, req, facts)
	stop()
	window.note(unit)
	unit.SetEffect(seam.EffectObserved)
	return facts, window, ctx.Err()
}
