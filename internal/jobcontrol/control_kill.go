package jobcontrol

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type termResult int

const (
	termPending      termResult = iota // the process is not published yet; the post-record worker ends it
	termRequested                      // a terminate request was issued by this stop
	termAlreadyEnded                   // the group had already ended; nothing to kill
	termUnconfirmed                    // the native request may have happened; the next stop sends it again
	termFailed                         // the request failed; a later stop tries again
)

func (r termResult) String() string {
	switch r {
	case termRequested:
		return "terminate_requested"
	case termAlreadyEnded:
		return "already_ended"
	case termUnconfirmed:
		return "terminate_unconfirmed"
	case termFailed:
		return "terminate_failed"
	}
	return "pending_launch"
}

// killFirst ends the owned process group before anything is recorded. It only
// looks at what is already published, so it never waits: a job still launching
// is left to the worker that runs after the record.
// The second result identifies a prior issued or uncertain request.
func (a *Authority) killFirst(e *execution, commandID seam.OpaqueID) (termResult, bool) {
	select {
	case <-e.ready:
	default:
		return termPending, false
	}
	select {
	case <-e.done:
		return termAlreadyEnded, false
	default:
	}
	if e.process == nil {
		return termAlreadyEnded, false
	}
	return a.sendTerminate(e, commandID)
}

// terminate is the follow-up a stop makes after killFirst (once launch has published the
// process). It does not repeat a request this stop already confirmed, but it does send
// again when an earlier request was left unconfirmed.
func (a *Authority) terminate(e *execution, commandID seam.OpaqueID) termResult {
	if e.killSent.Load() {
		e.terminationEvidenceMu.Lock()
		unconfirmed := len(e.terminationUnconfirmed) != 0
		e.terminationEvidenceMu.Unlock()
		if !unconfirmed {
			return termRequested
		}
	}
	result, _ := a.sendTerminate(e, commandID)
	return result
}

// sendTerminate sends the kill to the owned process group. Every fresh stop sends it: a
// repeat cannot hurt the group (it is ending already), while skipping it would
// leave a stop whose first request was unconfirmed (a panic or an unknown
// native outcome) with no request at all. The caller decides what a repeat is
// called (already_stopping); this function only reports what the request did.
func (a *Authority) sendTerminate(e *execution, commandID seam.OpaqueID) (termResult, bool) {
	probe, stopProbe := context.WithCancel(context.Background())
	stopProbe()
	if observed, _ := e.process.Wait(probe); observed.RootExited && observed.GroupEmpty {
		return termAlreadyEnded, false
	}
	started := time.Now()
	ctx, cancel := durableContext()
	err := terminateOwned(ctx, e.process)
	cancel()
	elapsed := time.Since(started).Milliseconds()
	if err == nil {
		e.terminationEvidenceMu.Lock()
		repeat := e.killSent.Swap(true)
		cleared := len(e.terminationUnconfirmed)
		e.terminationUnconfirmed = nil // a confirmed request settles the earlier unknown one
		e.terminationEvidenceMu.Unlock()
		if repeat {
			a.note(slog.LevelInfo, "job terminate re-sent", "receipt", true, "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID,
				"command_id", commandID, "decision", "terminate_requested", "earlier_unconfirmed", cleared, "elapsed_ms", elapsed)
		}
		return termRequested, repeat
	}
	if terminationRequestUnconfirmed(err) {
		// The native request may already have happened. Say so, keep the
		// cause, and leave the next stop free to send it again.
		e.terminationEvidenceMu.Lock()
		repeat := e.killSent.Swap(true)
		if e.terminationUnconfirmed == nil {
			e.terminationUnconfirmed = make(map[seam.OpaqueID]error)
		}
		e.terminationUnconfirmed[commandID] = err
		e.terminationEvidenceMu.Unlock()
		a.recordProcessError(e, "terminate_request", err)
		a.note(slog.LevelWarn, "job terminate unconfirmed", "receipt", true, "job_id", e.job.JobID, "job_attempt_id", e.job.JobAttemptID,
			"command_id", commandID, "repeat", repeat, "cause", err.Error(), "elapsed_ms", elapsed,
			"effect", "the group may already be ending; the next stop sends the request again")
		return termUnconfirmed, repeat
	}
	a.recordProcessError(e, "terminate_request", err)
	return termFailed, false
}

// note logs one receipt. A logging failure must never undo or interrupt a control that has
// already taken effect, so it is contained here (as recordProcessError does for process evidence).
func (a *Authority) note(level slog.Level, msg string, args ...any) {
	defer func() { _ = recover() }()
	a.Logger.Log(context.Background(), level, msg, args...)
}

// awaitCancelRecord blocks until any stop that has begun finishes recording, so
// settlement reads the job record that includes that stop. It waits on this
// one execution only.
func (e *execution) awaitCancelRecord() {
	e.recordMu.Lock()
	e.recordMu.Unlock() //nolint:staticcheck // an empty critical section is the barrier
}
