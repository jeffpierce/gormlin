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

func (p *pass) archiveCommandJobs(cutoff time.Time, rule func(jobfiles.Job) error) {
	p.archiveKind(seam.StorageKindCommand, cutoff, rule, nil)
}

// archiveKind moves the hot jobs of one kind that are old enough. The hot index contains summaries; only placement
// can decide whether to move a candidate, by running rule on the job under its lease. before is an optional
// look at the summary (and, for work jobs, at what the owners say) that skips an item without taking the lease.
func (p *pass) archiveKind(kind string, cutoff time.Time, rule func(jobfiles.Job) error, before func(jobfiles.Job) string) {
	t := p.tally(kind)
	jobs, err := p.s.cfg.Jobs.ListEnvelopes(kind)
	if err != nil {
		p.itemFailed(t, "list", kind, err)
		return
	}
	for _, job := range jobs {
		if p.ctx.Err() != nil {
			return
		}
		t.considered++
		var reason string
		switch {
		case !jobTime(job).Before(cutoff):
			reason = "too_young"
		case before != nil:
			reason = before(job) // names a job that is not finished in its own kind's words (a goal is not finished, a run is not terminal)
		case job.State == jobfiles.StateRunning:
			reason = seam.StorageSkipRunning
		}
		if reason != "" {
			t.skip(reason)
			p.s.cfg.Log.Debug("storage sweep: skipped listed job", "module", "storage", "job_id", job.ID, "reason", reason)
			continue
		}
		size := p.itemBytes(jobfiles.KindFolder(kind), job.ID)
		err := p.s.cfg.Lifecycle.ArchiveIf(job.ID, By, rule)
		if p.refused(t, job.ID, err) {
			continue
		}
		if err != nil {
			_, archived, readErr := p.s.cfg.Jobs.ReadRetained(job.ID)
			if archived || (readErr != nil && !jobfiles.IsMissing(readErr)) {
				p.s.unfinished[job.ID] = kind
				err = errors.Join(err, readErr)
			}
			p.itemFailed(t, "archive", job.ID, err)
			continue
		}
		p.itemDone(t, "archive", job.ID)
		p.holdsMoves++
		t.archived++
		t.before += size
		t.after += size
		t.moved += size
		p.rest()
	}
}

func (p *pass) refused(t *tally, id string, err error) bool {
	if !errors.Is(err, joblifecycle.ErrNoLongerEligible) && !errors.Is(err, jobfiles.ErrNotArchived) {
		return false
	}
	reason := "placement_changed"
	var r refusal
	if errors.As(err, &r) {
		reason = r.code
	}
	t.skip(reason)
	p.s.cfg.Log.Info("storage sweep: placement refused", "module", "storage", "job_id", id, "reason", reason, "cause", err, "effect", "left in place")
	return true
}

// finishUnfinished finishes the archives an earlier pass left half done. rules holds the rule of each kind whose
// archiving is on (a kind with no rule is switched off in the settings, and its half-finished archive waits).
func (p *pass) finishUnfinished(rules map[string]func(jobfiles.Job) error) {
	for id, kind := range p.s.unfinished {
		if p.ctx.Err() != nil {
			return
		}
		t := p.tally(kind)
		rule := rules[kind]
		t.considered++
		if rule == nil {
			t.skip("auto_archive_off")
			p.s.cfg.Log.Info("storage sweep: half-finished archive left", "module", "storage", "job_id", id, "reason", "auto_archive_off", "effect", "retry when enabled")
			continue
		}
		if kind == seam.StorageKindChild && p.s.cfg.Work != nil {
			// the delivery check the rule leans on was made for the file as it was; the archived file is the same one
			full, _, readErr := p.s.cfg.Jobs.ReadRetained(id)
			if readErr == nil {
				readErr = p.s.cfg.Work.ChildSettled(p.ctx, full)
			}
			if readErr != nil {
				p.itemFailed(t, "finish_archive", id, readErr)
				continue
			}
			p.settled[id] = full.UpdatedAt
		}
		err := p.s.cfg.Lifecycle.FinishArchive(id, By, rule)
		if p.refused(t, id, err) {
			if errors.Is(err, jobfiles.ErrNotArchived) {
				delete(p.s.unfinished, id)
				p.s.cfg.Log.Info("storage sweep: half-finished archive dropped", "module", "storage", "job_id", id, "cause", err)
			}
			continue
		}
		if jobfiles.IsMissing(err) {
			delete(p.s.unfinished, id)
			t.skip("missing")
			p.s.cfg.Log.Info("storage sweep: half-finished archive dropped", "module", "storage", "job_id", id, "cause", err)
			continue
		}
		if err != nil {
			p.itemFailed(t, "finish_archive", id, err)
			continue
		}
		delete(p.s.unfinished, id)
		t.archived++
		p.itemDone(t, "finish_archive", id)
		p.s.cfg.Log.Info("storage sweep: finished an archive an earlier pass left half done", "module", "storage", "job_id", id)
	}
}
