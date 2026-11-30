package palace

// index_run_unit.go — the one terminal event of an index worker attempt. The
// worker's owner (runWorker) starts the unit and ends it by defer after the
// run's last state is persisted, so the event names what the snapshot holds:
// completed, partial (completed with failed or stale records), cancelled
// (stopped or interrupted), superseded (another attempt owns the run), or
// failed with the typed cause and the stage it stopped at. Per-record detail
// is counted on the unit; the run's own Issues map keeps which record failed.

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const indexRunUnitKind = "palace.index.run"

// startIndexRunUnit begins the attempt's unit. ctx carries the unit of the
// command that launched the attempt, when there was one (launch).
func (s *IndexService) startIndexRunUnit(ctx context.Context, database, runID string, attempt int) (context.Context, *diag.Unit) {
	ctx, unit := diag.StartUnit(ctx, s.store.log, diag.UnitSpec{Kind: indexRunUnitKind, Module: seam.ModulePalace})
	unit.Set("database", database)
	unit.Set("run_id", runID)
	unit.Set("attempt", attempt)
	// A path that returns without saying how the run ended must read as
	// unknown, never as a clean completion.
	unit.SetOutcome(seam.UnitOutcomeUnknown)
	unit.SetEffect(seam.EffectUnknown)
	return ctx, unit
}

// describeIndexRun records what the attempt was asked to do.
func describeIndexRun(unit *diag.Unit, run indexRun) {
	unit.Set("command_id", run.CommandID)
	unit.Set("mode", run.Mode)
	unit.Set("archive", run.Archive)
	unit.Set("config_revision", run.Profile.ConfigRevision)
	unit.Set("model", run.Profile.Model)
	unit.Set("target_count", len(run.Targets))
}

// tallyIndexRun records the run's persisted counts as they stood at the end.
func tallyIndexRun(unit *diag.Unit, run indexRun) {
	unit.Set("run_state", run.State)
	unit.Set("run_total", run.Total)
	unit.Set("run_pending", run.Pending)
	unit.Set("run_succeeded", run.Succeeded)
	unit.Set("run_failed", run.Failed)
	unit.Set("run_stale", run.Stale)
	unit.Set("run_deleted", run.Deleted)
}

// indexRunFailed ends the unit as failed at stage (the token the old
// diagnostic called its outcome) with a cause that keeps err whole: a typed
// error keeps its own code, phase and chain; anything else keeps its text and
// unwrap chain under the Palace cause token.
func indexRunFailed(unit *diag.Unit, stage string, phase seam.Phase, cause string, err error) {
	unit.SetOutcome(seam.UnitOutcomeFailed)
	unit.SetEffect(seam.EffectUnknown)
	unit.Set("stage", stage)
	unit.SetCause(indexRunCause(phase, cause, err))
}

func indexRunCause(phase seam.Phase, cause string, err error) seam.Cause {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		c := seam.CauseFromTypedError(typed)
		if c.Type == "" {
			c.Type = cause
		}
		if c.Phase == "" {
			c.Phase = phase
		}
		return c
	}
	c := seam.Cause{Source: "internal/palace", Type: cause, Phase: phase}
	if err != nil {
		c.Detail = err.Error()
		for next := errors.Unwrap(err); next != nil && len(c.Chain) < 8; next = errors.Unwrap(next) {
			c.Chain = append(c.Chain, next.Error())
		}
	}
	return c
}

// indexRecordCause is the cause a partial end carries for a failed record.
// It keeps the failure's code, source, type, phase and retryability and no
// free text: a provider's message or chain can echo the record's own content,
// and a partial event is retained in Recent problems. The run's Issues keep
// the record's bounded message.
func indexRecordCause(err error) seam.Cause {
	c := indexRunCause(seam.PhaseProvider, "record_failed", err)
	c.Detail, c.Chain = "", nil
	return c
}

// indexRunCompleted ends the unit from the run's persisted completion. A
// partial end carries the latest record failure's cause (recordCause; empty
// when only stale records made the run partial).
func indexRunCompleted(unit *diag.Unit, finished indexRun, recordCause seam.Cause) {
	tallyIndexRun(unit, finished)
	unit.SetEffect(seam.EffectCommitted)
	if finished.State == indexStateCompletedErrors {
		unit.SetOutcome(seam.UnitOutcomePartial)
		unit.SetCause(recordCause)
		return
	}
	unit.SetOutcome(seam.UnitOutcomeCompleted)
}

// indexRunSettled ends the unit from settleWorker's committed stop.
func indexRunSettled(unit *diag.Unit, run indexRun) {
	tallyIndexRun(unit, run)
	unit.SetEffect(seam.EffectCommitted)
	unit.SetOutcome(seam.UnitOutcomeCancelled)
}

// indexRunSuperseded: another attempt, or a state change, owns the run now,
// so this attempt wrote nothing at its end. Records it settled before that
// (committed) stay committed.
func indexRunSuperseded(unit *diag.Unit, committed bool) {
	unit.Set("stage", "settlement_skipped")
	unit.Set("settlement", "attempt_or_state_changed")
	unit.SetEffect(seam.EffectNone)
	if committed {
		unit.SetEffect(seam.EffectCommitted)
	}
	unit.SetOutcome(seam.UnitOutcomeSuperseded)
}
