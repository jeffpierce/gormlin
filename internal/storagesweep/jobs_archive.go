package storagesweep

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func finished(state string) bool {
	return state == jobfiles.StateDone || state == jobfiles.StateFailed || state == jobfiles.StateCancelled
}

// stoppedOrCompleted is a goal that was stopped or completed (its envelope mirrors the goal's own state:
// goals.jobState writes done for completed and cancelled for stopped, and held or running for the rest).
func stoppedOrCompleted(state string) bool {
	return state == jobfiles.StateDone || state == jobfiles.StateCancelled
}

// notFinishedReason is why a job that is not final is left alone.
func notFinishedReason(kind, state string) string {
	switch {
	case kind == seam.StorageKindGoal:
		return seam.StorageSkipGoalNotFinished
	case state == jobfiles.StateInterrupted:
		return skipInterrupted
	case kind == seam.StorageKindDAG && state == jobfiles.StateHeld:
		return seam.StorageSkipHeldTask
	case kind == seam.StorageKindDAG:
		return seam.StorageSkipRunNotTerminal
	case state == jobfiles.StateRunning:
		return seam.StorageSkipRunning
	case state == jobfiles.StateHeld:
		return seam.StorageSkipHeld
	}
	return seam.StorageSkipRunning
}

// archiveJobs moves every hot job of kind that finished more than after ago into jobs/archive/, through
// the lifecycle's Archive. after 0 means never. One job that cannot be moved is logged and left for the
// next pass; the others go on.
func (p *pass) archiveJobs(kind string, after time.Duration) {
	if after <= 0 {
		return
	}
	t := p.tally(kind)
	jobs, err := p.s.cfg.Jobs.ListEnvelopes(kind)
	if err != nil {
		p.itemFailed(t, "list", kind, err)
		return
	}
	cutoff := p.now.Add(-after)
	for _, job := range jobs {
		if p.ctx.Err() != nil {
			return
		}
		if job.Kind != kind {
			continue
		}
		at := job.UpdatedAt
		if at.IsZero() {
			at = job.CreatedAt
		}
		if at.After(cutoff) {
			continue // not old enough yet; not worth counting
		}
		if at.IsZero() {
			t.skip(skipAgeUnknown) // no time on the file at all: never guess an age for something that deletes later
			continue
		}
		reason, err := p.guard(kind, job)
		if err != nil {
			p.itemFailed(t, "check", job.ID, err)
			continue
		}
		if reason != "" {
			t.skip(reason)
			continue
		}
		size := p.itemBytes(jobfiles.Folder, job.ID)
		if err := p.s.cfg.Lifecycle.Archive(job.ID, By); err != nil {
			p.itemFailed(t, "archive", job.ID, err)
			continue
		}
		p.itemDone(t, "archive", job.ID)
		p.ledger.stamp(job.ID, kind, p.now)
		t.archived++
		t.before += size
		t.after += size // a move frees the hot directory, not the disk; only a delete or a compressed transcript does
		t.moved += size
		p.rest()
	}
}

// guard is the never-touch list. It returns the reason a job is left alone, or "" when it may be moved.
// An error means the check itself could not be made, and the job is left alone too.
func (p *pass) guard(kind string, job jobfiles.Job) (string, error) {
	switch kind {
	case seam.StorageKindGoal:
		if !stoppedOrCompleted(job.State) {
			return notFinishedReason(kind, job.State), nil
		}
		return "", nil
	case seam.StorageKindCommand:
		if !finished(job.State) {
			return notFinishedReason(kind, job.State), nil
		}
		return p.commandResultGuard(job)
	case seam.StorageKindChild:
		if !finished(job.State) {
			return notFinishedReason(kind, job.State), nil
		}
		view, err := p.dagState()
		if err != nil {
			return "", err
		}
		if view.runningChildren[job.ID] {
			return seam.StorageSkipParentNotTerminal, nil
		}
		return p.childResultGuard(job)
	case seam.StorageKindDAG:
		if !finished(job.State) {
			return notFinishedReason(kind, job.State), nil
		}
		return p.dagRunGuard(job)
	}
	return "", nil
}

// countReplayRecords reports the DAG command records old enough to be archived by age. They are the
// idempotency evidence of DAG commands, no job owner is registered for the kind, and the Archived view
// does not list them, so the sweep leaves them where they are and says so.
func (p *pass) countReplayRecords(after time.Duration) {
	if after <= 0 {
		return
	}
	records, err := p.s.cfg.Jobs.ListEnvelopes(seam.StorageKindDAGCommand)
	if err != nil {
		p.itemFailed(p.tally(seam.StorageKindDAGCommand), "list", seam.StorageKindDAGCommand, err)
		return
	}
	cutoff := p.now.Add(-after)
	for _, record := range records {
		if record.Kind == seam.StorageKindDAGCommand && finished(record.State) && !record.UpdatedAt.After(cutoff) {
			p.tally(seam.StorageKindDAGCommand).skip(skipKeptForReplay)
		}
	}
}
