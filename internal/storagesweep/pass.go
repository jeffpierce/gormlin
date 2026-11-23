package storagesweep

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Skip reasons this package adds to the ones seam.StorageSkip* names.
const (
	skipInterrupted   = "interrupted"     // stopped by a restart; it may still be resumed, so it is not archived
	skipAgeUnknown    = "age_unknown"     // the job file carries no time, so its age cannot be told
	skipKeptForReplay = "kept_for_replay" // a DAG command record is idempotency evidence with no archive owner
)

// tally is what one pass did to one kind of file.
type tally struct {
	kind                      string
	archived, deleted, failed int
	before, after, moved      int64 // disk bytes the touched items took before and after; moved = bytes renamed into the archive
	skipped                   map[string]int
}

func (t *tally) skip(reason string) {
	if t.skipped == nil {
		t.skipped = map[string]int{}
	}
	t.skipped[reason]++
}

func (t *tally) skippedTotal() (n int) {
	for _, c := range t.skipped {
		n += c
	}
	return n
}

func (t *tally) skippedText() string {
	reasons := make([]string, 0, len(t.skipped))
	for r := range t.skipped {
		reasons = append(reasons, r)
	}
	sort.Strings(reasons)
	parts := make([]string, 0, len(reasons))
	for _, r := range reasons {
		parts = append(parts, fmt.Sprintf("%s=%d", r, t.skipped[r]))
	}
	return strings.Join(parts, ",")
}

// pass is one sweep. It reads the settings once, at its start, so a change in Admin applies to the next pass.
type pass struct {
	s        *Sweeper
	ctx      context.Context
	now      time.Time
	trigger  string
	settings seam.StorageSettings
	tallies  map[string]*tally
	order    []string

	runsChecked bool // the DAG runs were confirmed readable this pass
	runsErr     error

	dctx   context.Context // the prepared delete context and when and how often it was used (jobs_delete.go)
	dBuilt time.Time
	dCount int
}

func (p *pass) tally(kind string) *tally {
	if t, ok := p.tallies[kind]; ok {
		return t
	}
	t := &tally{kind: kind}
	p.tallies[kind] = t
	p.order = append(p.order, kind)
	return t
}

func hours(n int) time.Duration { return time.Duration(n) * time.Hour }
func days(n int) time.Duration  { return time.Duration(n) * 24 * time.Hour }

func (s *Sweeper) pass(ctx context.Context, trigger string) (seam.StorageSweepReply, error) {
	started := s.cfg.Now()
	settings, err := s.cfg.Settings.ReadStorageSettings(ctx)
	if err != nil {
		return seam.StorageSweepReply{}, fmt.Errorf("read the storage settings: %w", err)
	}
	p := &pass{s: s, ctx: ctx, now: started, trigger: trigger, settings: settings, tallies: map[string]*tally{}}
	s.cfg.Log.Debug("storage sweep started", "module", "storage", "trigger", trigger,
		"archive_command_jobs_after_hours", settings.ArchiveCommandJobsAfterHours, "archive_work_jobs_after_days", settings.ArchiveWorkJobsAfterDays,
		"archive_transcripts_after_days", settings.ArchiveTranscriptsAfterDays, "delete_archived_command_jobs_after_days", settings.DeleteArchivedCommandJobsAfterDays,
		"delete_archived_work_jobs_after_days", settings.DeleteArchivedWorkJobsAfterDays, "delete_archived_transcripts_after_days", settings.DeleteArchivedTranscriptsAfterDays)
	p.finishUnfinished()
	p.archiveJobs(seam.StorageKindCommand, hours(settings.ArchiveCommandJobsAfterHours))
	for _, kind := range []string{seam.StorageKindChild, seam.StorageKindDAG, seam.StorageKindGoal} {
		p.archiveJobs(kind, days(settings.ArchiveWorkJobsAfterDays))
	}
	p.countReplayRecords(days(settings.ArchiveWorkJobsAfterDays))
	p.deleteArchivedJobs()
	p.transcripts()
	p.deleteTranscripts()
	p.removeLeftoverTemps()
	reply := p.reply(started)
	p.logFinished(reply)
	return reply, ctx.Err()
}

var kindOrder = []string{seam.StorageKindCommand, seam.StorageKindChild, seam.StorageKindDAG, seam.StorageKindGoal, seam.StorageKindDAGCommand,
	seam.StorageKindTranscript, seam.StorageKindArchivedCmd}

func (p *pass) reply(started time.Time) seam.StorageSweepReply {
	out := seam.StorageSweepReply{Kinds: []seam.StorageSweepKind{}}
	skipped := 0
	for _, kind := range kindOrder {
		t, ok := p.tallies[kind]
		if !ok || t.archived+t.deleted+t.failed+t.skippedTotal() == 0 {
			continue // nothing to say about this kind
		}
		row := seam.StorageSweepKind{Kind: kind, Archived: t.archived, Deleted: t.deleted, Failed: t.failed, BytesBefore: t.before, BytesAfter: t.after, Skipped: []seam.StorageSkipReason{}}
		reasons := make([]string, 0, len(t.skipped))
		for r := range t.skipped {
			reasons = append(reasons, r)
		}
		sort.Strings(reasons)
		for _, r := range reasons {
			row.Skipped = append(row.Skipped, seam.StorageSkipReason{Reason: r, Count: t.skipped[r]})
		}
		out.Kinds = append(out.Kinds, row)
		out.Archived += t.archived
		out.Deleted += t.deleted
		out.Failed += t.failed
		out.BytesBefore += t.before
		out.BytesAfter += t.after
		skipped += t.skippedTotal()
	}
	out.ElapsedMS = p.s.cfg.Now().Sub(started).Milliseconds()
	switch {
	case out.Archived+out.Deleted+out.Failed == 0 && skipped == 0:
		out.Message = "Nothing was old enough to clean up."
	case out.Archived+out.Deleted+out.Failed == 0:
		out.Message = fmt.Sprintf("Nothing could be cleaned up right now. %d old items were left alone because they are still in use or waiting on something.", skipped)
	default:
		out.Message = fmt.Sprintf("Archived %d and deleted %d.", out.Archived, out.Deleted)
		if out.Failed > 0 {
			out.Message += fmt.Sprintf(" %d could not be changed and will be tried again next pass.", out.Failed)
		}
		if skipped > 0 {
			out.Message += fmt.Sprintf(" %d more were left alone because they are still in use or waiting on something.", skipped)
		}
	}
	return out
}

// logFinished writes one INFO line per kind the pass changed or failed on; a pass that did nothing is silent.
func (p *pass) logFinished(reply seam.StorageSweepReply) {
	for _, kind := range kindOrder {
		t, ok := p.tallies[kind]
		if !ok || t.archived+t.deleted+t.failed == 0 {
			continue
		}
		p.s.cfg.Log.Info("storage sweep finished", "module", "storage", "receipt", true, "trigger", p.trigger, "kind", kind, "archived", t.archived, "deleted", t.deleted,
			"failed", t.failed, "bytes_before", t.before, "bytes_after", t.after, "moved_bytes", t.moved, "skipped_by_reason", t.skippedText(), "elapsed_ms", reply.ElapsedMS)
	}
}

// itemFailed is the WARN for one item that could not be changed. The same refusal on the next pass is
// logged at DEBUG, so a job that can never be deleted does not repeat a WARN every hour.
func (p *pass) itemFailed(t *tally, what, id string, err error) {
	t.failed++
	key := t.kind + "/" + what + "/" + id
	cause := err.Error()
	level := p.s.cfg.Log.Warn
	if p.s.causes[key] == cause {
		level = p.s.cfg.Log.Debug
	}
	if len(p.s.causes) > 20000 {
		p.s.causes = map[string]string{}
	}
	p.s.causes[key] = cause
	level("storage sweep: item not changed", "module", "storage", "kind", t.kind, "step", what, "id", id, "cause", cause, "effect", "left as it is; tried again next pass")
}

func (p *pass) itemDone(t *tally, what, id string) { delete(p.s.causes, t.kind+"/"+what+"/"+id) }

func (p *pass) rest() {
	if p.s.cfg.Pause > 0 {
		select {
		case <-p.ctx.Done():
		case <-time.After(p.s.cfg.Pause):
		}
	}
}
