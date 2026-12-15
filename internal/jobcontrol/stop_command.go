package jobcontrol

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only the live owner can issue a stop. Keep the command identities here
// so a replay can read its journal progress without first retrying the OS.
type liveStop struct {
	recorded   chan struct{}
	result     termResult
	unrecorded *stopFollowUp // A counted follow-up after an admission error, published by recorded.
}

type stopFollowUp struct {
	done    chan struct{}
	result  termResult // Published with killMS when done closes.
	killMS  int64
	claimed atomic.Bool
}

// followUnrecordedStop runs the original caller's follow-up and retains its
// outcome in case the journal is writable on replay.
func (a *Authority) followUnrecordedStop(e *execution, commandID seam.OpaqueID, follow *stopFollowUp) {
	defer a.controls.Done()
	defer close(follow.done)
	<-e.ready
	select {
	case <-e.done:
		return
	default:
	}
	if e.process != nil {
		started := time.Now()
		follow.result = a.terminate(e, commandID)
		follow.killMS = time.Since(started).Milliseconds()
	}
}

// recoverStopProgress can recover a newly saved or previously unconfirmed
// admission. Its worker only publishes the original follow-up's outcome.
func (a *Authority) recoverStopProgress(e *execution, admission seam.JobCancelAdmission, follow *stopFollowUp) {
	if follow == nil || admission.Action.State != seam.JobActionAdmitted ||
		!follow.claimed.CompareAndSwap(false, true) || !a.beginControl() {
		return
	}
	job, id := admission.Job, admission.Action.Receipt.CommandID
	a.note(slog.LevelInfo, "job stop receipt recovered", "receipt", true, "job_id", job.JobID, "job_attempt_id", job.JobAttemptID,
		"command_id", id, "replayed", admission.Replayed, "effect", "saving the original follow-up outcome without another native stop")
	go func() {
		defer a.controls.Done()
		<-follow.done
		if follow.result == termPending {
			a.cancelOwnerDone(e, job, id)
			return
		}
		a.recordCancelProgress(job, id, follow.result, follow.killMS)
	}()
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
