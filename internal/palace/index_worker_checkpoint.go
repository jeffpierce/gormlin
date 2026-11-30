package palace

// index_worker_checkpoint.go — how a failed reconcile checkpoint ends an index
// worker attempt. A cancellation error is a plain stop. A real save failure
// keeps its own cause on the run unit even when a stop or shutdown races it:
// the worker still settles the run once its context is done, as it always
// has, but the event ends failed with the save's cause rather than cancelled.

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// indexCheckpoint names the checkpoint that failed and how to report it.
type indexCheckpoint struct {
	database, runID string
	memoryID        int64
	stage           string     // the run unit's stage token
	phase           seam.Phase // the cause's phase
	cause           string     // the cause type for an untyped error
	message         string     // the operator-facing runtime failure
}

func (s *IndexService) checkpointFailed(ctx context.Context, unit *diag.Unit, settle func() error, cp indexCheckpoint, err error) {
	if errors.Is(err, context.Canceled) {
		_ = settle()
		return
	}
	if ctx.Err() != nil {
		unit.Set("stopped_during_failure", true)
		if settleErr := settle(); settleErr != nil {
			// The save failure is the event's cause; the settlement's own
			// failure is kept beside it rather than replacing it.
			unit.Set("settlement_failure", settleErr.Error())
		}
	} else {
		s.markRuntimeFailure(cp.database, cp.runID, cp.message)
	}
	unit.Set("memory_id", cp.memoryID)
	indexRunFailed(unit, cp.stage, cp.phase, cp.cause, err)
}
