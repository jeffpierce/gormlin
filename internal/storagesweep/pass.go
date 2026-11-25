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
	skipInterrupted = "interrupted" // stopped by a restart; it may still be resumed, so it is not archived
	skipAgeUnknown  = "age_unknown" // the job file carries no time, so its age cannot be told
)

// tally is what one pass did to one kind of file.
type tally struct {
	kind                                  string
	considered, archived, deleted, failed int
	before, after, moved                  int64 // disk bytes the touched items took before and after; moved = bytes renamed into the archive
	skipped                               map[string]int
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
	s       *Sweeper
	ctx     context.Context
	now     time.Time
	trigger string
	tallies map[string]*tally
	order   []string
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

func (s *Sweeper) pass(ctx context.Context, trigger string) (seam.StorageSweepReply, error) {
	started := s.cfg.Now()
	p := &pass{s: s, ctx: ctx, now: started, trigger: trigger, tallies: map[string]*tally{}}
	settings, err := s.cfg.Settings.ReadStorageSettings(ctx)
	if err != nil {
		p.itemFailed(p.tally(seam.StorageKindCommand), "settings", "storage", err)
		reply := p.reply(started)
		p.logFinished(reply)
		return reply, fmt.Errorf("read the storage settings: %w", err)
	}
	after := hours(settings.ArchiveCommandJobsAfterHours)
	s.cfg.Log.Debug("storage sweep started", "module", "storage", "trigger", trigger, "archive_command_jobs_after_hours", settings.ArchiveCommandJobsAfterHours)
	if after > 0 {
		cutoff := started.Add(-after)
		rule := archiveRule(cutoff, s.cfg.Jobs.RestoredAt)
		p.finishUnfinished(rule)
		p.archiveCommandJobs(cutoff, rule)
	} else {
		p.finishUnfinished(nil)
	}
	p.pruneRunEvidence(settings)
	reply := p.reply(started)
	p.logFinished(reply)
	return reply, ctx.Err()
}

func (p *pass) reply(started time.Time) seam.StorageSweepReply {
	out := seam.StorageSweepReply{Kinds: []seam.StorageSweepKind{}}
	skipped := 0
	for _, kind := range p.order {
		t := p.tallies[kind]
		if t.archived+t.deleted+t.failed+t.skippedTotal() == 0 {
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
		if kind != KindRunEvidence { // the Storage page's hot-storage totals count job files, not run evidence copies
			out.BytesBefore += t.before
			out.BytesAfter += t.after
		}
		skipped += t.skippedTotal()
	}
	out.ElapsedMS = p.s.cfg.Now().Sub(started).Milliseconds()
	switch {
	case out.Archived+out.Deleted+out.Failed == 0 && skipped == 0:
		out.Message = "Nothing was old enough to clean up."
	case out.Archived+out.Deleted+out.Failed == 0:
		out.Message = fmt.Sprintf("Nothing could be cleaned up right now. %d items were skipped.", skipped)
	default:
		out.Message = fmt.Sprintf("Archived %d.", out.Archived)
		if out.Deleted > 0 {
			out.Message += fmt.Sprintf(" Removed %d superseded run evidence copies.", out.Deleted)
		}
		if out.Failed > 0 {
			out.Message += fmt.Sprintf(" %d could not be changed and will be tried again next pass.", out.Failed)
		}
		if skipped > 0 {
			out.Message += fmt.Sprintf(" %d more were skipped.", skipped)
		}
	}
	return out
}

func (p *pass) logFinished(reply seam.StorageSweepReply) {
	t := p.tally(seam.StorageKindCommand)
	p.s.cfg.Log.Info("storage sweep finished", "module", "storage", "receipt", true, "trigger", p.trigger, "kind", t.kind, "considered", t.considered, "archived", t.archived, "skipped_by_reason", t.skippedText(), "failed", t.failed, "bytes_before", t.before, "bytes_after", t.after, "moved_bytes", t.moved, "elapsed_ms", reply.ElapsedMS)
}

// itemFailed is the WARN for one item that could not be changed. The same refusal on the next pass is
// logged at DEBUG, so a job that can never be moved does not repeat a WARN every hour.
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
