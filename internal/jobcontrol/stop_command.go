package jobcontrol

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only the live owner can issue a stop. Keep the command identities here
// so a replay can read its journal progress without first retrying the OS.
type liveStop struct {
	recorded chan struct{}
	result   termResult
}

func (e *execution) reserveStop(id seam.OpaqueID) (*liveStop, bool) {
	e.terminationEvidenceMu.Lock()
	defer e.terminationEvidenceMu.Unlock()
	if previous := e.stopCommands[id]; previous != nil {
		return previous, false
	}
	if len(e.stopCommands) == seam.JobMaxActionsPerJob {
		return nil, false
	}
	if e.stopCommands == nil {
		e.stopCommands = make(map[seam.OpaqueID]*liveStop)
	}
	stop := &liveStop{recorded: make(chan struct{})}
	e.stopCommands[id] = stop
	return stop, true
}

func (s *liveStop) previousResult(ctx context.Context) (termResult, error) {
	wait, cancel := durableContext()
	defer cancel()
	select {
	case <-s.recorded:
		return s.result, nil
	case <-ctx.Done():
		return termPending, ctx.Err()
	case <-wait.Done():
		return termPending, wait.Err()
	}
}

func (a *Authority) issueStop(e *execution, c seam.JobCancelCommand, qualifyMS int64) (termResult, bool, int64) {
	first := !e.cancelIntent.Swap(true)
	e.launchCancel()
	started := time.Now()
	result, sent := a.killFirst(e, c.CommandID)
	if result == termRequested {
		first = !sent
	}
	killMS := time.Since(started).Milliseconds()
	a.note(slog.LevelInfo, "job stop issued", "receipt", true, "job_id", c.JobID, "job_attempt_id", c.JobAttemptID,
		"command_id", c.CommandID, "operation_id", c.Actor.OperationID, "decision", killDecision(result, first),
		"qualify_ms", qualifyMS, "kill_ms", killMS)
	return result, first, killMS
}
