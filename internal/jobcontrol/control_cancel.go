package jobcontrol

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Cancel issues a fresh stop before recording it. If the live replay index
// fills, the action journal distinguishes new commands from replays before
// another effect is issued. No revision or expected id is compared. The
// job is named by JobID and its current attempt is resolved here. A repeat (the
// job already stopping or ended) is a success whose Disposition says so. The one
// authority check kept is that the actor is the job's own principal; any of its endpoints (the desktop, the phone)
// may stop it, and which one acted is recorded, not matched (Jeff, gormlin:185).
func (a *Authority) Cancel(ctx context.Context, command seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	arrived := time.Now()
	if command.JobID == "" {
		return seam.JobCancelAdmission{}, problem(seam.CodeJobInvalid, "job_id is required")
	}
	if command.CommandID == "" {
		return seam.JobCancelAdmission{}, problem(seam.CodeJobInvalid, "cancel command identity is invalid")
	}
	if a.closing.Load() {
		a.note(slog.LevelInfo, "job cancel not applied", "receipt", true, "job_id", command.JobID, "command_id", command.CommandID,
			"decision", "owner_closing", "effect", "shutdown ends every live job itself")
		return seam.JobCancelAdmission{}, problem(seam.CodeJobDenied, "command-job owner is shutting down")
	}
	actor, err := a.QualifyJobActor(ctx, command.Actor)
	if err != nil {
		return seam.JobCancelAdmission{}, err
	}
	command.Actor = actor
	qualifyMS := time.Since(arrived).Milliseconds()
	e := a.liveByJobID(command.JobID)
	if e == nil {
		e = a.awaitPublished(command.JobID)
	}
	if e != nil {
		p := e.job.Producer
		if p.PrincipalID != "" && p.PrincipalID != actor.Endpoint.PrincipalID {
			return seam.JobCancelAdmission{}, problem(seam.CodeJobDenied, "cancel actor is not the job's principal")
		}
		if command.JobAttemptID != "" && command.JobAttemptID != e.job.JobAttemptID {
			a.note(slog.LevelInfo, "job cancel resolved the current attempt", "receipt", true, "job_id", command.JobID,
				"given_attempt_id", command.JobAttemptID, "job_attempt_id", e.job.JobAttemptID)
		}
		command.JobTarget = e.job.JobTarget
	} else if command.JobTarget, err = a.resolveTarget(ctx, command.JobTarget); err != nil {
		return seam.JobCancelAdmission{}, err
	}
	var (
		first  = true
		killed = termPending
		killMS int64
		stop   *liveStop
		fresh  bool
	)
	if e != nil {
		stop, fresh = e.reserveStop(command.CommandID)
		if stop != nil && !fresh {
			if killed, err = stop.previousResult(ctx); err != nil {
				return seam.JobCancelAdmission{}, err
			}
		}
		// Held shared until the record is written: the owner's settlement waits
		// for it, so the outcome it reads includes this stop.
		e.recordMu.RLock()
		if fresh {
			killed, first, killMS = a.issueStop(e, command, qualifyMS)
			stop.result = killed
		}
	}
	started := time.Now()
	recordCtx, cancel := durableContext() // The stop does not depend on the caller's request staying open.
	command.LiveStopIndexFull = e != nil && stop == nil
	admission, err := a.Store.AdmitCancel(recordCtx, command)
	cancel()
	recordMS := time.Since(started).Milliseconds()
	if e != nil {
		if stop == nil {
			// The journal alone can identify fresh commands after the index fills.
			if err != nil {
				a.note(slog.LevelWarn, "job cancel blocked by full live stop index", "receipt", true,
					"job_id", command.JobID, "job_attempt_id", command.JobAttemptID, "command_id", command.CommandID,
					"limit", seam.JobMaxActionsPerJob, "cause", err.Error(), "cause_code", errorCode(err),
					"effect", "no native stop issued without journal admission")
			} else if !admission.Replayed && admission.Job.State != seam.JobTerminal {
				a.note(slog.LevelWarn, "live stop index full", "job_id", command.JobID, "command_id", command.CommandID,
					"limit", seam.JobMaxActionsPerJob, "effect", "journal admitted a fresh stop")
				killed, first, killMS = a.issueStop(e, command, qualifyMS)
			}
		}
		e.recordMu.RUnlock()
		if fresh {
			// Count the follow-up before releasing replays. Shutdown can
			// otherwise leave a replay waiting for a worker it prevented.
			if err != nil && a.beginControl() {
				stop.unrecorded = &stopFollowUp{done: make(chan struct{})}
				go a.followUnrecordedStop(e, command.CommandID, stop.unrecorded)
			}
			close(stop.recorded)
		}
	}
	recorded := err == nil
	if err != nil {
		if stop == nil {
			return seam.JobCancelAdmission{}, err
		}
		// The stop was attempted before the record; failing the caller now would hide whatever it did. The reply
		// and this line say what the native request did and what is known of the receipt, nothing more.
		a.note(slog.LevelWarn, "job cancel record failed after the stop", "receipt", true, "job_id", command.JobID,
			"command_id", command.CommandID, "decision", killed.String(), "cause", err.Error(), "cause_code", errorCode(err),
			"effect", unrecordedStopEffect(killed, err))
		admission = unrecordedStop(e, command, killed, err)
	}
	// The store reports the stop intent. Only the execution owner knows
	// whether the native request failed. Keep the recorded action intact
	// for executeCancel, which reports the outcome of the follow-up.
	if admission.Replayed && admission.Job.State != seam.JobTerminal {
		if admission.Action.State == seam.JobActionFailed || (admission.Action.State == seam.JobActionAdmitted && killed == termFailed) {
			admission.Disposition = seam.JobCancelStopFailed
		}
	} else if killed == termFailed && admission.Job.State != seam.JobTerminal {
		admission.Disposition = seam.JobCancelStopFailed
	} else if first && killed == termRequested && admission.Disposition == seam.JobCancelAlreadyStopping {
		admission.Disposition = seam.JobCancelStopping
	} else if !first && admission.Disposition == seam.JobCancelStopping {
		admission.Disposition = seam.JobCancelAlreadyStopping
	}
	a.note(slog.LevelInfo, "job cancel served", "receipt", true, "job_id", admission.Job.JobID, "job_attempt_id", admission.Job.JobAttemptID,
		"command_id", command.CommandID, "operation_id", actor.OperationID, "disposition", admission.Disposition,
		"replayed", admission.Replayed, "recorded", recorded, "qualify_ms", qualifyMS, "kill_ms", killMS, "record_ms", recordMS,
		"total_ms", time.Since(arrived).Milliseconds())
	if stop != nil && !fresh {
		if recorded && admission.Job.State != seam.JobTerminal {
			a.recoverStopProgress(e, admission, stop.unrecorded)
		}
		return admission, nil
	}
	if !recorded || admission.Replayed || admission.Job.State == seam.JobTerminal || !a.beginControl() {
		return admission, nil
	}
	go func() {
		defer a.controls.Done()
		a.executeCancel(admission)
	}()
	return admission, nil
}

// beginControl counts one control worker in, unless the owner is closing. It
// holds admitMu only for that instant.
func (a *Authority) beginControl() bool {
	a.admitMu.RLock()
	defer a.admitMu.RUnlock()
	if a.closing.Load() {
		return false
	}
	a.controls.Add(1)
	return true
}

func (a *Authority) liveByJobID(id seam.OpaqueID) *execution {
	a.mu.Lock()
	defer a.mu.Unlock()
	for target, e := range a.live {
		if target.JobID == id {
			return e
		}
	}
	return nil
}

// awaitPublished covers the instants between a job's durable admission and its
// publication in live: a start in flight is waited for, briefly, never a lock.
func (a *Authority) awaitPublished(id seam.OpaqueID) *execution {
	deadline := time.Now().Add(2 * time.Second)
	for a.starting.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		if e := a.liveByJobID(id); e != nil {
			return e
		}
	}
	return nil
}

type jobIDLookup interface {
	Lookup(context.Context, seam.OpaqueID) (seam.JobRecord, error)
}

// resolveTarget names the job's current attempt from its id alone.
func (a *Authority) resolveTarget(ctx context.Context, target seam.JobTarget) (seam.JobTarget, error) {
	lookup, ok := a.Store.(jobIDLookup)
	if !ok {
		if target.JobAttemptID == "" {
			return target, problem(seam.CodeJobInvalid, "job_attempt_id is required by this store")
		}
		return target, nil
	}
	record, err := lookup.Lookup(ctx, target.JobID)
	if err != nil {
		return target, err
	}
	return record.JobTarget, nil
}

// Reason codes of a stop whose receipt the store did not confirm saved.
const (
	// reasonReceiptNotSaved: the store refused to write the receipt for the job file's size; the action carries that
	// size and the bound (ReceiptNotSaved).
	reasonReceiptNotSaved = "receipt_not_saved"
	// reasonRecordUnavailable: the record failed some other way (a read, a busy store, a failed write); whether the
	// receipt was saved is unknown.
	reasonRecordUnavailable = "record_unavailable"
)

// unrecordedStop is the reply for a stop whose receipt the store did not confirm. It is a success, because the stop
// was attempted first, but its state is what the native request did: termination_requested only when a terminate
// request was issued, failed when the request failed, and admitted while it is unconfirmed or waits for launch. A
// group that had already ended is already_ended. Only a typed write refusal says the receipt was not saved, with
// the size and the bound; any other cause says its status is unknown. Nothing else of the cause goes on the wire.
func unrecordedStop(e *execution, command seam.JobCancelCommand, killed termResult, cause error) seam.JobCancelAdmission {
	job := e.job
	job.CancelRequested = true
	created := time.Now().UTC()
	state, disposition := seam.JobActionAdmitted, seam.JobCancelStopping
	switch killed {
	case termRequested:
		state = seam.JobActionRequested
	case termFailed:
		state = seam.JobActionFailed
	case termAlreadyEnded:
		disposition = seam.JobCancelAlreadyEnded
	}
	admission := seam.JobCancelAdmission{Job: job, Disposition: disposition, Action: seam.JobAction{
		Receipt: seam.JobActionReceipt{JobTarget: job.JobTarget, CommandID: command.CommandID, Actor: command.Actor, CreatedAt: created},
		State:   state, ReasonCode: reasonRecordUnavailable, UpdatedAt: created}}
	if overBound, ok := filestore.WriteRefusal(cause); ok {
		admission.Action.ReasonCode = reasonReceiptNotSaved
		admission.Action.ReceiptNotSaved = &seam.JobFileOverBound{FileBytes: overBound.Bytes, FileBound: overBound.Bound}
	}
	return admission
}

// unrecordedStopEffect is the log's effect for a stop whose receipt the store did not confirm: what the native
// request did, then what is known of the receipt.
func unrecordedStopEffect(killed termResult, cause error) string {
	var stop string
	switch killed {
	case termRequested:
		stop = "a terminate request was issued to the job's processes"
	case termAlreadyEnded:
		stop = "the job's processes had already ended"
	case termUnconfirmed:
		stop = "the terminate request is unconfirmed (it may have happened); the follow-up sends it again"
	case termFailed:
		stop = "the terminate request failed; the follow-up tries once more"
	default:
		stop = "the job had not launched; its launch was cancelled and the follow-up stops it after launch"
	}
	if _, ok := filestore.WriteRefusal(cause); ok {
		return stop + "; its action receipt was not saved"
	}
	return stop + "; whether its action receipt was saved is unknown"
}

func killDecision(result termResult, first bool) string {
	switch {
	case result == termAlreadyEnded:
		return "already_ended"
	case result == termPending:
		return "kill_after_launch"
	case result == termFailed, result == termUnconfirmed:
		return result.String()
	case !first:
		return "already_stopping"
	}
	return "stopping"
}
