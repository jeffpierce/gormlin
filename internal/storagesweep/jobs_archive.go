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
// the lifecycle's Archive. after 0 means never. Each job is read again from its file and checked against the
// never-touch list immediately before it moves (guardFresh). One job that cannot be moved is logged and left for
// the next pass; the others go on.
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
		at := jobTime(job)
		if at.After(cutoff) {
			continue // not old enough yet; not worth counting
		}
		if at.IsZero() {
			t.skip(skipAgeUnknown) // no time on the file at all: never guess an age for something that deletes later
			continue
		}
		if !archivableState(kind, job.State) {
			t.skip(notFinishedReason(kind, job.State))
			continue
		}
		fresh, v, err := p.guardFresh(kind, job, cutoff)
		switch {
		case err != nil:
			p.itemFailed(t, "check", job.ID, err)
			continue
		case v.changed:
			continue
		case v.reason != "":
			t.skip(v.reason)
			continue
		}
		size := p.itemBytes(jobfiles.Folder, fresh.ID)
		if err := p.s.cfg.Lifecycle.Archive(fresh.ID, By); err != nil {
			p.noteUnfinished(fresh)
			p.itemFailed(t, "archive", fresh.ID, err)
			continue
		}
		p.itemDone(t, "archive", fresh.ID)
		t.archived++
		t.before += size
		t.after += size // a move frees the hot directory, not the disk; only a delete or a compressed transcript does
		t.moved += size
		p.rest()
	}
}

func archivableState(kind, state string) bool {
	if kind == seam.StorageKindGoal {
		return stoppedOrCompleted(state)
	}
	return finished(state)
}

// noteUnfinished remembers a job whose Archive failed after its envelope had already moved into the archive: it
// is no longer in the hot list, so no later pass would see it, but its owner still holds a copy. The next pass
// archives it again, which finishes the owner's part.
func (p *pass) noteUnfinished(job jobfiles.Job) {
	if _, archived, err := p.s.cfg.Jobs.ReadRetained(job.ID); err == nil && archived {
		p.s.unfinished[job.ID] = job.Kind
	}
}

// finishUnfinished repeats the Archive of every job an earlier pass left half done.
func (p *pass) finishUnfinished() {
	for id, kind := range p.s.unfinished {
		if p.ctx.Err() != nil {
			return
		}
		t := p.tally(kind)
		if err := p.s.cfg.Lifecycle.Archive(id, By); err != nil {
			p.itemFailed(t, "finish_archive", id, err)
			continue
		}
		delete(p.s.unfinished, id)
		p.itemDone(t, "finish_archive", id)
		p.s.cfg.Log.Info("storage sweep: finished an archive an earlier pass left half done", "module", "storage", "job_id", id, "kind", kind)
	}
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
