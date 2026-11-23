package storagesweep

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Skip reasons a delete refusal is counted under (a refusal that is a plain fact about the placement is not a failure).
const (
	skipArchiveAgeUnknown = "archive_age_unknown" // archived before archive times were recorded: never deleted by age
	skipNotYetDue         = "archived_recently"   // archived again since the sweep looked
	skipRestored          = "restored"            // moved back out of the archive since the sweep looked
)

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

// deleteArchivedJobs removes archived jobs whose archive age passed the delete threshold of their kind: command
// jobs (reported as archived_command) and, when the person set a number, child, DAG and goal jobs. The age is the
// archive time the lifecycle wrote when it moved the job (jobfiles.ArchiveStampExt); a job archived before that
// existed has none and is never deleted by age. The list below only picks what may be due. The deletion itself is
// joblifecycle.DeleteArchived, which decides again, under the lock that places the job, that it is archived and
// old enough, and which runs every guard of the kind (the result fence, the goal's children, the child's
// delivery) in unattended mode, so an owed result refuses it. A threshold of 0 means never.
func (p *pass) deleteArchivedJobs() {
	soonest := time.Duration(0)
	for _, after := range []time.Duration{p.deleteAfter(seam.StorageKindCommand), p.deleteAfter(seam.StorageKindChild)} {
		if after > 0 && (soonest == 0 || after < soonest) {
			soonest = after
		}
	}
	if soonest == 0 {
		return
	}
	stamps, unstamped, err := p.s.cfg.Jobs.ArchiveStamps(p.ctx)
	if err != nil {
		p.itemFailed(p.tally(seam.StorageKindArchivedCmd), "list_archive", "jobs/archive", err)
		return
	}
	if unstamped > 0 {
		for i := 0; i < unstamped; i++ {
			p.tally(seam.StorageKindArchivedCmd).skip(skipArchiveAgeUnknown)
		}
	}
	sort.Slice(stamps, func(i, j int) bool { return stamps[i].At.Before(stamps[j].At) })
	for _, row := range stamps {
		if p.ctx.Err() != nil {
			return
		}
		if p.now.Sub(row.At) < soonest {
			break // sorted oldest first: nothing after this is due under any threshold
		}
		job, archived, err := p.s.cfg.Jobs.ReadRetained(row.ID)
		if err != nil || !archived {
			if err != nil && !jobfiles.IsMissing(err) {
				p.itemFailed(p.tally(seam.StorageKindArchivedCmd), "read_archived", row.ID, err)
			}
			continue // gone or restored since the stamps were listed
		}
		after := p.deleteAfter(job.Kind)
		if after <= 0 || p.now.Sub(row.At) < after {
			continue
		}
		dctx, err := p.deleteContext()
		if err != nil {
			p.itemFailed(p.tally(seam.StorageKindArchivedCmd), "prepare_delete", "jobs/archive", err)
			return
		}
		p.deleteOne(dctx, job, p.now.Add(-after))
	}
}

// A prepared delete context is used for at most this many deletions or this long, then read again: what it holds
// is a view of one moment (see goals.CommandChildren), and a goal may tag a retained job after it was read.
const (
	deleteBatch    = 50
	deleteBatchAge = 10 * time.Second
)

// deleteContext is the context the next deletion runs with. Composition may add what each deletion would
// otherwise read the whole retained inventory for (Config.PrepareDelete); it is read here, before any lifecycle
// lock is taken, once per batch of deletions instead of once per deletion.
func (p *pass) deleteContext() (context.Context, error) {
	if p.s.cfg.PrepareDelete == nil {
		return p.ctx, nil
	}
	if p.dctx != nil && p.dCount < deleteBatch && time.Since(p.dBuilt) < deleteBatchAge {
		p.dCount++
		return p.dctx, nil
	}
	ctx, err := p.s.cfg.PrepareDelete(p.ctx)
	if err != nil {
		return nil, err
	}
	p.dctx, p.dBuilt, p.dCount = ctx, time.Now(), 1
	return ctx, nil
}

func (p *pass) deleteOne(ctx context.Context, job jobfiles.Job, cutoff time.Time) {
	label := job.Kind
	if label == seam.StorageKindCommand {
		label = seam.StorageKindArchivedCmd
	}
	t := p.tally(label)
	size := p.itemBytes(jobfiles.ArchiveFolder, job.ID)
	err := p.s.cfg.Lifecycle.DeleteArchived(ctx, job.ID, By, cutoff)
	switch {
	case err == nil:
		p.itemDone(t, "delete", job.ID)
		t.deleted++
		t.before += size
		p.rest()
	case errors.Is(err, jobfiles.ErrArchiveAgeUnknown):
		t.skip(skipArchiveAgeUnknown)
	case errors.Is(err, jobfiles.ErrArchivedTooRecently):
		t.skip(skipNotYetDue)
	case errors.Is(err, jobfiles.ErrNotArchived):
		t.skip(skipRestored)
	default:
		// A guard said the job still matters (an owed result, a goal that holds it, a run that reads it), or the
		// files could not be removed: counted, logged with the cause, and tried again next pass.
		p.itemFailed(t, "delete", job.ID, err)
	}
}
