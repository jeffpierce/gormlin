package storagesweep

import (
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func finished(state string) bool {
	return state == jobfiles.StateDone || state == jobfiles.StateFailed || state == jobfiles.StateCancelled
}

// notFinishedReason is why a command job that is not final is left alone.
func notFinishedReason(state string) string {
	switch state {
	case jobfiles.StateInterrupted:
		return skipInterrupted
	case jobfiles.StateHeld:
		return seam.StorageSkipHeld
	}
	return seam.StorageSkipRunning
}

// archiveCommandJobs moves every hot command job that finished more than after ago into jobs/archive/, through the
// lifecycle's ArchiveIf. after 0 means never. Each job is read again from its file and checked against the
// never-touch list immediately before it moves (guardFresh). One job that cannot be moved is logged and left for
// the next pass; the others go on.
func (p *pass) archiveCommandJobs(after time.Duration) {
	if after <= 0 {
		return
	}
	const kind = seam.StorageKindCommand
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
			t.skip(skipAgeUnknown) // no time on the file at all: never guess an age
			continue
		}
		if !finished(job.State) {
			t.skip(notFinishedReason(job.State))
			continue
		}
		fresh, v, err := p.guardFresh(job, cutoff)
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
		// The checks above ran outside the placement lock and the owed-result one can take a while; ArchiveIf runs the
		// age and write-time rule again under the lock, so a job a person restored after them is left alone.
		err = p.s.cfg.Lifecycle.ArchiveIf(fresh.ID, By, p.stillDue(cutoff))
		if errors.Is(err, joblifecycle.ErrNoLongerEligible) {
			t.skip(skipChanged)
			p.s.cfg.Log.Info("storage sweep: command job left, it changed after it was checked", "module", "storage", "job_id", fresh.ID, "cause", err.Error(), "effect", "not moved; looked at again next pass")
			continue
		}
		if err != nil {
			p.noteUnfinished(fresh)
			p.itemFailed(t, "archive", fresh.ID, err)
			continue
		}
		p.itemDone(t, "archive", fresh.ID)
		t.archived++
		t.before += size
		t.after += size // a move frees the hot directory, not the disk
		t.moved += size
		p.rest()
	}
}

// noteUnfinished remembers a job whose Archive failed after its envelope had already moved into the archive: it
// is no longer in the hot list, so no later pass would see it, but its owner still holds a copy.
func (p *pass) noteUnfinished(job jobfiles.Job) {
	if _, archived, err := p.s.cfg.Jobs.ReadRetained(job.ID); err == nil && archived {
		p.s.unfinished[job.ID] = struct{}{}
	}
}

// finishUnfinished finishes the archive of every job an earlier pass left half done, but only a job the pass
// would archive now: a command job, auto-archive on (after > 0), old enough, its result not owed, and still in the
// archive. One a person restored is forgotten and never moved again (FinishArchive itself refuses a job that is
// not archived, under the lock that places it, so a restore that lands between this check and the call is also
// respected). One the settings or the job's state no longer allow stays remembered and is looked at next pass.
func (p *pass) finishUnfinished(after time.Duration) {
	cutoff := p.now.Add(-after)
	for id := range p.s.unfinished {
		if p.ctx.Err() != nil {
			return
		}
		t := p.tally(seam.StorageKindCommand)
		job, archived, err := p.s.cfg.Jobs.ReadRetained(id)
		switch {
		case jobfiles.IsMissing(err):
			delete(p.s.unfinished, id)
			p.s.cfg.Log.Info("storage sweep: half-finished archive dropped", "module", "storage", "job_id", id, "cause", "the job no longer exists")
			continue
		case err != nil:
			p.itemFailed(t, "finish_archive", id, err)
			continue
		case !archived || job.Kind != seam.StorageKindCommand:
			delete(p.s.unfinished, id)
			p.s.cfg.Log.Info("storage sweep: half-finished archive dropped", "module", "storage", "job_id", id, "kind", job.Kind, "archived", archived,
				"cause", "the job was restored or is not a command job", "effect", "it is not moved again")
			continue
		case after <= 0 || jobTime(job).After(cutoff):
			p.s.cfg.Log.Debug("storage sweep: half-finished archive left", "module", "storage", "job_id", id, "cause", "auto-archive is off or the job is not old enough now")
			continue
		}
		owed, why, err := p.s.cfg.Owed.ResultOwed(p.ctx, job)
		if err != nil {
			p.itemFailed(t, "finish_archive", id, err)
			continue
		}
		if owed {
			p.s.cfg.Log.Debug("storage sweep: half-finished archive left", "module", "storage", "job_id", id, "cause", why)
			continue
		}
		err = p.s.cfg.Lifecycle.FinishArchive(id, By)
		if errors.Is(err, jobfiles.ErrNotArchived) {
			delete(p.s.unfinished, id)
			p.s.cfg.Log.Info("storage sweep: half-finished archive dropped", "module", "storage", "job_id", id, "cause", "the job was restored since it was checked", "effect", "it is not moved again")
			continue
		}
		if err != nil {
			p.itemFailed(t, "finish_archive", id, err)
			continue
		}
		delete(p.s.unfinished, id)
		p.itemDone(t, "finish_archive", id)
		p.s.cfg.Log.Info("storage sweep: finished an archive an earlier pass left half done", "module", "storage", "job_id", id, "kind", job.Kind)
	}
}
