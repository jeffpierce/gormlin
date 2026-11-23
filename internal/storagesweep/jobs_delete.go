package storagesweep

import (
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// deleteArchived removes archived jobs whose archive age passed the delete threshold: archived command
// jobs (reported as archived_command) and, when the person set a number, archived child, DAG and goal
// jobs. Only a job that is in jobs/archive/ right now is deleted, and joblifecycle's Delete still refuses
// one that owes a result or whose owner cannot vouch for it. A threshold of 0 means never.
func (p *pass) deleteArchived() {
	l := p.ledger
	ids, err := p.s.cfg.Files.List(jobfiles.ArchiveFolder, ".json")
	if err != nil {
		p.itemFailed(p.tally(seam.StorageKindArchivedCmd), "list", jobfiles.ArchiveFolder, err)
		return
	}
	present := make(map[string]bool, len(ids))
	for _, name := range ids {
		present[strings.TrimSuffix(name, ".json")] = true
	}
	for id := range l.entries {
		if !present[id] {
			l.forget(id) // deleted, or moved back out by hand
		}
	}
	for id := range present {
		if _, known := l.entries[id]; known || p.ctx.Err() != nil {
			continue
		}
		job, archived, err := p.s.cfg.Jobs.ReadRetained(id)
		if err != nil {
			p.itemFailed(p.tally(seam.StorageKindArchivedCmd), "first_sight", id, err)
			continue
		}
		if archived {
			l.stamp(id, job.Kind, p.now) // archived by hand or before the ledger: the delete clock starts now
		}
	}
	due := make([]string, 0)
	for id, entry := range l.entries {
		if after := p.deleteAfter(entry.Kind); after > 0 && p.now.Sub(entry.At) >= after {
			due = append(due, id)
		}
	}
	sort.Strings(due)
	for _, id := range due {
		if p.ctx.Err() != nil {
			return
		}
		p.deleteOne(id, l.entries[id])
	}
}

// deleteAfter is the delete threshold for an archived job of kind; 0 means never (and any kind this sweep
// does not own, such as setup jobs, is never deleted).
func (p *pass) deleteAfter(kind string) time.Duration {
	switch kind {
	case seam.StorageKindCommand:
		return days(p.settings.DeleteArchivedCommandJobsAfterDays)
	case seam.StorageKindChild, seam.StorageKindDAG, seam.StorageKindGoal:
		return days(p.settings.DeleteArchivedWorkJobsAfterDays)
	}
	return 0
}

func (p *pass) deleteOne(id string, entry ledgerEntry) {
	label := entry.Kind
	if label == seam.StorageKindCommand {
		label = seam.StorageKindArchivedCmd
	}
	t := p.tally(label)
	job, archived, err := p.s.cfg.Jobs.ReadRetained(id)
	switch {
	case jobfiles.IsMissing(err):
		p.ledger.forget(id)
		return
	case err != nil:
		p.itemFailed(t, "read_archived", id, err)
		return
	case !archived || job.Kind != entry.Kind:
		p.ledger.forget(id) // not what the ledger says: restamped from now at the next pass
		return
	case !finished(job.State) && job.State != jobfiles.StateInterrupted:
		t.skip(notFinishedReason(job.Kind, job.State))
		return
	}
	if job.Kind == seam.StorageKindCommand {
		owed, why, owedErr := jobs.ResultOwed(job)
		if owedErr != nil {
			p.itemFailed(t, "check", id, owedErr)
			return
		}
		if owed {
			p.s.cfg.Log.Debug("storage sweep: archived command job kept, its result is still owed", "module", "storage", "job_id", id, "cause", why)
			t.skip(seam.StorageSkipUndeliveredResult)
			return
		}
	}
	size := p.itemBytes(jobfiles.ArchiveFolder, id)
	if err := p.s.cfg.Lifecycle.Delete(id, By); err != nil {
		p.itemFailed(t, "delete", id, err)
		return
	}
	p.itemDone(t, "delete", id)
	p.ledger.forget(id)
	t.deleted++
	t.before += size
	p.rest()
}
