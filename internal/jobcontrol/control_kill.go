package jobcontrol

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type termResult int

const (
	termPending      termResult = iota // the process is not published yet; the post-record worker ends it
	termRequested                      // a terminate request was issued (now or by an earlier stop)
	termAlreadyEnded                   // the group had already ended; nothing to kill
	termUnconfirmed                    // the native request may have happened; not repeated
	termFailed                         // the request failed; a later stop may try again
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
func (a *Authority) killFirst(e *execution, commandID seam.OpaqueID) termResult {
	select {
	case <-e.ready:
	default:
		return termPending
	}
	select {
	case <-e.done:
		return termAlreadyEnded
	default:
	}
	if e.process == nil {
		return termAlreadyEnded
	}
	return a.terminate(e, commandID)
}

// terminate sends the kill to the owned process group once. A repeat stop does
// not send it again (a second request cannot add to the first), and an
// unconfirmed request is never repeated blindly.
func (a *Authority) terminate(e *execution, commandID seam.OpaqueID) termResult {
	if e.killSent.Load() {
		e.terminationEvidenceMu.Lock()
		unconfirmed := len(e.terminationUnconfirmed) != 0
		e.terminationEvidenceMu.Unlock()
		if unconfirmed {
			return termUnconfirmed
		}
		return termRequested
	}
	probe, stopProbe := context.WithCancel(context.Background())
	stopProbe()
	if observed, _ := e.process.Wait(probe); observed.RootExited && observed.GroupEmpty {
		return termAlreadyEnded
	}
	if !e.killSent.CompareAndSwap(false, true) {
		return termRequested // another stop is sending it
	}
	ctx, cancel := durableContext()
	err := terminateOwned(ctx, e.process)
	cancel()
	if err == nil {
		return termRequested
	}
	if terminationRequestUnconfirmed(err) {
		// The native request may already have happened; retain the admitted
		// action for terminal observation rather than claiming failure.
		e.terminationEvidenceMu.Lock()
		if e.terminationUnconfirmed == nil {
			e.terminationUnconfirmed = make(map[seam.OpaqueID]error)
		}
		e.terminationUnconfirmed[commandID] = err
		e.terminationEvidenceMu.Unlock()
		a.recordProcessError(e, "terminate_request", err)
		return termUnconfirmed
	}
	e.killSent.Store(false)
	a.recordProcessError(e, "terminate_request", err)
	return termFailed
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
