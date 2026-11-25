package storagesweep

import (
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveAndDelete is the body of a pass: archive what is old enough, then delete what has been archived longer than
// the person asked. Each switch is one setting; 0 turns that step off. A step never stops the next: a kind that
// fails says so in its own row and the others still run.
func (p *pass) archiveAndDelete(settings seam.StorageSettings) {
	commandAfter, workAfter, transcriptAfter := hours(settings.ArchiveCommandJobsAfterHours), days(settings.ArchiveWorkJobsAfterDays), days(settings.ArchiveTranscriptsAfterDays)
	commandCutoff, workCutoff := p.now.Add(-commandAfter), p.now.Add(-workAfter)
	rules := map[string]func(jobfiles.Job) error{}
	var commandRule func(jobfiles.Job) error
	if commandAfter > 0 {
		commandRule = archiveRule(commandCutoff, p.s.cfg.Jobs.RestoredAt)
		rules[seam.StorageKindCommand] = commandRule
	}
	if workAfter > 0 {
		for kind, rule := range p.workRules(workCutoff) {
			rules[kind] = rule
		}
	}
	p.finishUnfinished(rules)
	if commandRule != nil {
		p.archiveCommandJobs(commandCutoff, commandRule)
	}
	if workAfter > 0 {
		p.archiveWorkJobs(workCutoff)
	}
	if transcriptAfter > 0 && p.s.cfg.Transcripts != nil {
		p.archiveTranscripts(transcriptAfter)
	}
	commandDelete, workDelete := days(settings.DeleteArchivedCommandJobsAfterDays), days(settings.DeleteArchivedWorkJobsAfterDays)
	if commandDelete > 0 || (workDelete > 0 && p.s.cfg.Work != nil) {
		p.deleteArchivedJobs(commandDelete, workDelete)
	}
	if transcriptDelete := days(settings.DeleteArchivedTranscriptsAfterDays); transcriptDelete > 0 && p.s.cfg.Transcripts != nil {
		p.deleteArchivedTranscripts(transcriptDelete)
	}
	if p.s.cfg.Transcripts != nil {
		p.removeLeftoverSummaries()
	}
}

// removeLeftoverSummaries clears the summaries of archived chats a person deleted by hand, whatever the delete settings
// are: nothing else removes them. The conversation store logs what it removed; a failure to list is this pass's.
func (p *pass) removeLeftoverSummaries() {
	removed, err := p.s.cfg.Transcripts.RemoveLeftoverArchiveSummaries(p.ctx)
	if err != nil && p.ctx.Err() == nil {
		p.itemFailed(p.tally(seam.StorageKindTranscript), "leftover_summaries", "transcripts", err)
		return
	}
	p.s.cfg.Log.Debug("storage sweep: leftover archived summaries checked", "module", "storage", "removed", removed)
}

// archiveTranscripts gzips the conversations that have been idle for after. Everything that decides "in use" is
// the conversation store's (ArchiveCandidates, and the same checks again under its locks): a conversation open
// in a tab or the window's selection, a standing agent's Main, one with a turn running or a message queued, a
// worker or command still running, an unfinished goal or Jobs run, or a hold waiting for an answer is left, and
// its reasons are counted by name.
func (p *pass) archiveTranscripts(after time.Duration) {
	t := p.tally(seam.StorageKindTranscript)
	tr := p.s.cfg.Transcripts
	idleBefore := p.now.Add(-after)
	list, err := tr.ArchiveCandidates(p.ctx, idleBefore)
	if err != nil {
		p.itemFailed(t, "list", "transcripts", err)
		return
	}
	for _, c := range list {
		if p.ctx.Err() != nil {
			return
		}
		t.considered++
		id := string(c.ConversationID)
		if c.CheckErr != nil {
			p.itemFailed(t, "check", id, c.CheckErr)
			continue
		}
		if reasons := c.BusyReasons(); len(reasons) > 0 {
			t.skip(reasons[0])
			p.s.cfg.Log.Debug("storage sweep: conversation in use", "module", "storage", "conversation_id", id, "reasons", reasons)
			continue
		}
		res, err := tr.ArchiveForStorageSweep(p.ctx, c.ConversationID, idleBefore)
		var busy *conversation.ArchiveBusyError
		if errors.As(err, &busy) {
			t.skip(busy.Reasons[0])
			continue // the conversation store logged the reasons at the decision
		}
		if err != nil {
			p.itemFailed(t, "archive", id, err)
			continue
		}
		p.itemDone(t, "archive", id)
		t.archived++
		t.before += res.OriginalBytes
		t.after += res.CompressedBytes
		p.s.cfg.Log.Debug("storage sweep: conversation archived", "module", "storage", "conversation_id", id, "idle_since", c.LastAppend.Format(time.RFC3339),
			"original_bytes", res.OriginalBytes, "compressed_bytes", res.CompressedBytes)
		p.restFor(p.s.cfg.TranscriptPause) // compressing took CPU; leave room for the person's own work
	}
}
