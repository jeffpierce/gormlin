package storagesweep

import (
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func days(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

// deleteArchivedJobs removes archived jobs whose archive time is older than the person's delete setting for their
// kind (command jobs, or child/DAG/goal jobs; 0 = never). The archive time is the stamp written when the job was
// archived, so a job archived before stamps existed has none and is never deleted by age (counted in the receipt).
// Every guard of the job's kind still runs (joblifecycle.DeleteArchived): a result still owed, a goal that holds the
// job, a DAG run that needs it, refuses the delete and the job stays.
func (p *pass) deleteArchivedJobs(commandAfter, workAfter time.Duration) {
	rows, unstamped, err := p.s.cfg.Jobs.ArchiveStamps(p.ctx)
	if err != nil {
		p.itemFailed(p.tally(seam.StorageKindCommand), "list_archived", "jobs", err)
		return
	}
	p.unstamped += unstamped
	shortest := commandAfter
	if shortest == 0 || (workAfter > 0 && workAfter < shortest) {
		shortest = workAfter
	}
	var due []jobfiles.ArchiveStampRow
	for _, row := range rows {
		if row.At.Before(p.now.Add(-shortest)) {
			due = append(due, row)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].At.Before(due[j].At) })
	p.s.cfg.Log.Debug("storage sweep: archived jobs due for deletion", "module", "storage", "archived_with_time", len(rows), "unstamped", unstamped, "due", len(due))
	// The delete checks of command jobs read the goals' command children once and reuse them for a few seconds or a few
	// dozen deletions (goals.CommandChildren); a goal that tags a job after that is caught by the deletion's own fence.
	ctx, builtAt, built := p.ctx, time.Time{}, 0
	for _, row := range due {
		if p.ctx.Err() != nil {
			return
		}
		job, _, err := p.s.cfg.Jobs.ReadRetained(row.ID)
		if err != nil {
			p.itemFailed(p.tally(seam.StorageKindCommand), "read_archived", row.ID, err)
			continue
		}
		after := workAfter
		switch {
		case job.Kind == seam.StorageKindCommand:
			after = commandAfter
		case !workKind(job.Kind) || p.s.cfg.Work == nil:
			continue // setup jobs and the like: not this sweep's to delete
		}
		if after == 0 || !row.At.Before(p.now.Add(-after)) {
			continue
		}
		t := p.tally(job.Kind)
		t.considered++
		if job.Kind == seam.StorageKindChild && p.heldByGoal(t, job.ID) {
			continue
		}
		if p.s.cfg.Work != nil && job.Kind == seam.StorageKindCommand && (builtAt.IsZero() || built >= 25 || p.s.cfg.Now().Sub(builtAt) > 5*time.Second) {
			if ctx, err = p.s.cfg.Work.DeleteContext(p.ctx); err != nil {
				p.itemFailed(t, "delete_context", "jobs", err)
				continue
			}
			builtAt, built = p.s.cfg.Now(), 0
		}
		built++
		size := p.itemBytes(jobfiles.KindArchiveFolder(job.Kind), row.ID)
		err = p.s.cfg.Lifecycle.DeleteArchived(ctx, row.ID, By, p.now.Add(-after))
		switch {
		case errors.Is(err, jobfiles.ErrNotArchived), errors.Is(err, jobfiles.ErrArchivedTooRecently), errors.Is(err, jobfiles.ErrArchiveAgeUnknown):
			t.skip("archive_changed")
			p.s.cfg.Log.Info("storage sweep: delete refused, the archive changed", "module", "storage", "job_id", row.ID, "kind", job.Kind, "cause", err, "effect", "kept")
			continue
		case err != nil:
			p.itemFailed(t, "delete", row.ID, err)
			continue
		}
		p.itemDone(t, "delete", row.ID)
		t.deleted++
		t.freed += size
		t.before += size
		p.s.cfg.Log.Debug("storage sweep: archived job deleted", "module", "storage", "kind", job.Kind, "job_id", row.ID, "archived_at", row.At.Format(time.RFC3339), "bytes_freed", size)
		p.holdsMoves++
		p.rest()
	}
}

// heldByGoal says whether a retained goal lists the child job as its work; a goal reads its children while it runs and
// when it is looked at later, so the job stays.
func (p *pass) heldByGoal(t *tally, id string) bool {
	holds, err := p.holdsFor(true)
	if err != nil {
		p.itemFailed(t, "holds", id, err)
		return true
	}
	if goal, held := holds.AnyGoalChildren[id]; held {
		t.skip(seam.StorageSkipActiveGoal)
		p.s.cfg.Log.Debug("storage sweep: archived child kept, a goal lists it", "module", "storage", "job_id", id, "goal_id", goal)
		return true
	}
	return false
}

// deleteArchivedTranscripts removes archived conversations whose archive time is older than after. A conversation
// archived before archives were compressed has no recorded archive time and is never deleted by age.
func (p *pass) deleteArchivedTranscripts(after time.Duration) {
	t := p.tally(seam.StorageKindTranscript)
	tr := p.s.cfg.Transcripts
	rows, err := tr.ArchivedTranscripts(p.ctx)
	if err != nil {
		p.itemFailed(t, "list_archived", "transcripts", err)
		return
	}
	cutoff := p.now.Add(-after)
	for _, row := range rows {
		if p.ctx.Err() != nil {
			return
		}
		if row.ArchivedAt.IsZero() {
			p.unstamped++
			continue
		}
		if !row.ArchivedAt.Before(cutoff) {
			continue
		}
		t.considered++
		freed, err := tr.DeleteArchivedForStorageSweep(p.ctx, row.ConversationID, cutoff)
		var busy *conversation.ArchiveBusyError
		switch {
		case errors.As(err, &busy):
			t.skip(busy.Reasons[0])
			continue
		case errors.Is(err, conversation.ErrCatalogActionBusy):
			t.skip("catalog_action_busy")
			continue
		case errors.Is(err, conversation.ErrTranscriptNotArchived), errors.Is(err, conversation.ErrTranscriptArchivedRecently), errors.Is(err, conversation.ErrTranscriptArchiveAgeUnknown):
			t.skip("archive_changed")
			p.s.cfg.Log.Info("storage sweep: delete refused, the archive changed", "module", "storage", "kind", t.kind, "conversation_id", row.ConversationID, "cause", err, "effect", "kept")
			continue
		case err != nil:
			p.itemFailed(t, "delete", string(row.ConversationID), err)
			continue
		}
		p.itemDone(t, "delete", string(row.ConversationID))
		t.deleted++
		t.freed += freed
		t.before += freed
		p.s.cfg.Log.Debug("storage sweep: archived conversation deleted", "module", "storage", "kind", t.kind, "conversation_id", row.ConversationID, "archived_at", row.ArchivedAt.Format(time.RFC3339), "bytes_freed", freed)
		p.rest()
	}
}
