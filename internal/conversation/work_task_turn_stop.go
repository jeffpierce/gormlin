package conversation

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Stop that arrives between two turns of a Jobs task has no running
// operation to cancel, but the task is not over: the stop is recorded, so no
// further turn is admitted, and it is the task's outcome (operatorStopOwnsResult).

// taskTurnStopWait bounds how long a Stop waits for the turn that just ended to
// be captured, which is what says whether its task goes on.
const taskTurnStopWait = 10 * time.Second

// errTaskTurnSettling: the turn has ended and its result is not captured yet.
var errTaskTurnSettling = errors.New("the ended turn of this Jobs task is still being recorded; retry the Stop")

// stopReachesNextTurn reports whether an origin whose newest operation
// completed still owes its Jobs task another turn that a Stop must prevent.
func (s *Store) stopReachesNextTurn(p *WorkProducer, origin, operation seam.OpaqueID) (bool, error) {
	if s.taskTurns == nil || p.identity.Kind != seam.DAGRunWorkProducerKind {
		return false, nil
	}
	st, err := s.children()
	if err != nil {
		return false, err
	}
	for _, r := range st.originResults(origin) {
		if r.Source.OperationID == operation {
			_, open := st.openTaskTurn(origin)
			return open, nil
		}
	}
	return false, errTaskTurnSettling
}

// awaitTaskTurnCapture lets a Stop go round again while the turn that just
// ended is being captured. It reports false for any other cause or at its bound.
func awaitTaskTurnCapture(ctx context.Context, started time.Time, err error) bool {
	if !errors.Is(err, errTaskTurnSettling) || time.Since(started) > taskTurnStopWait {
		return false
	}
	signalWork(WorkChangeTaskTurn)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(20 * time.Millisecond):
		return true
	}
}
