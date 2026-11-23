package storagesweep

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// transcripts gzips every conversation that has been idle longer than the threshold, through the
// conversation store's own archive. The store decides what is in use (open in a tab, running, a live
// worker, a queued or saved message, an active goal, a running child or run, an open hold, an agent's Main)
// and checks again under its archive locks, together with the idle cutoff, immediately before it moves
// anything, so a busy conversation comes back as a skip reason here and is tried again next pass. A
// conversation that could not be checked is a WARN for that one; the rest of the list goes on. Nothing is
// compressed or deleted by this package.
func (p *pass) transcripts() {
	after := days(p.settings.ArchiveTranscriptsAfterDays)
	if after <= 0 {
		return
	}
	t := p.tally(seam.StorageKindTranscript)
	idleBefore := p.now.Add(-after)
	candidates, err := p.s.cfg.Transcripts.ArchiveCandidates(p.ctx, idleBefore)
	if err != nil {
		p.itemFailed(t, "list", "transcripts", err)
		return
	}
	for _, c := range candidates {
		if p.ctx.Err() != nil {
			return
		}
		id := string(c.ConversationID)
		if c.CheckErr != nil {
			p.itemFailed(t, "check", id, c.CheckErr)
			continue
		}
		if reasons := c.BusyReasons(); len(reasons) > 0 {
			t.skip(transcriptReason(reasons[0]))
			continue
		}
		result, err := p.s.cfg.Transcripts.ArchiveForStorageSweep(p.ctx, c.ConversationID, idleBefore)
		var busy *conversation.ArchiveBusyError
		switch {
		case errors.As(err, &busy) && len(busy.Reasons) > 0:
			t.skip(transcriptReason(busy.Reasons[0]))
		case err != nil:
			p.itemFailed(t, "archive", id, err)
		case result.OriginalBytes == 0 && result.CompressedBytes == 0:
			// already archived: the store did nothing
		default:
			p.itemDone(t, "archive", id)
			t.archived++
			t.before += result.OriginalBytes
			t.after += result.CompressedBytes
			p.rest()
		}
	}
}

// deleteTranscripts removes archived conversations whose archive age passed the threshold (0 means never, the
// default). The age is the modification time of the compressed archive file, which the archive path writes once
// at the moment it archives; an archive made before compression has no such time and is never deleted by age.
// The list only picks what may be due: the deletion is conversation.DeleteArchivedForStorageSweep, which checks
// again under its locks that the conversation is archived and old enough, never waits, and refuses what any
// delete refuses.
func (p *pass) deleteTranscripts() {
	after := days(p.settings.DeleteArchivedTranscriptsAfterDays)
	if after <= 0 {
		return
	}
	t := p.tally(seam.StorageKindTranscript)
	rows, err := p.s.cfg.Transcripts.ArchivedTranscripts(p.ctx)
	if err != nil {
		p.itemFailed(t, "list_archive", "transcripts/archive", err)
		return
	}
	cutoff := p.now.Add(-after)
	for _, row := range rows {
		if p.ctx.Err() != nil {
			return
		}
		id := string(row.ConversationID)
		switch {
		case row.ArchivedAt.IsZero():
			t.skip(skipArchiveAgeUnknown)
			continue
		case !row.ArchivedAt.Before(cutoff):
			continue
		}
		err := p.s.cfg.Transcripts.DeleteArchivedForStorageSweep(p.ctx, row.ConversationID, cutoff)
		switch {
		case err == nil:
			p.itemDone(t, "delete", id)
			t.deleted++
			p.rest()
		case errors.Is(err, conversation.ErrTranscriptArchiveAgeUnknown):
			t.skip(skipArchiveAgeUnknown)
		case errors.Is(err, conversation.ErrTranscriptArchivedRecently):
			t.skip(skipNotYetDue)
		case errors.Is(err, conversation.ErrTranscriptNotArchived):
			t.skip(skipRestored)
		default:
			p.itemFailed(t, "delete", id, err)
		}
	}
}

// transcriptReason maps the conversation store's busy names onto the ones the Storage page words.
func transcriptReason(name string) string {
	if name == "queued_inbox" {
		return seam.StorageSkipQueuedMessage
	}
	return name
}
