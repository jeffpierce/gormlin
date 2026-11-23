package storagesweep

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// transcripts gzips every conversation that has been idle longer than the threshold, through the
// conversation store's own archive. The store decides what is in use (open in a tab, running, a live
// worker, a queued message, an active goal, a running child or run, an open hold, an agent's Main) and
// checks again right before it moves anything, so a busy conversation comes back as a skip reason here and
// is tried again next pass. Nothing is compressed or deleted by this package.
func (p *pass) transcripts() {
	if n := p.settings.DeleteArchivedTranscriptsAfterDays; n > 0 {
		p.s.cfg.Log.Info("storage sweep: archived conversations are not deleted by the sweep", "module", "storage", "delete_archived_transcripts_after_days", n,
			"effect", "the setting is saved but no pass acts on it; delete an archived conversation from the Archived view")
	}
	after := days(p.settings.ArchiveTranscriptsAfterDays)
	if after <= 0 {
		return
	}
	t := p.tally(seam.StorageKindTranscript)
	candidates, err := p.s.cfg.Transcripts.ArchiveCandidates(p.ctx, p.now.Add(-after))
	if err != nil {
		p.itemFailed(t, "list", "transcripts", err)
		return
	}
	for _, c := range candidates {
		if p.ctx.Err() != nil {
			return
		}
		id := string(c.ConversationID)
		if reasons := c.BusyReasons(); len(reasons) > 0 {
			t.skip(transcriptReason(reasons[0]))
			continue
		}
		result, err := p.s.cfg.Transcripts.ArchiveForStorageSweep(p.ctx, c.ConversationID)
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

// transcriptReason maps the conversation store's busy names onto the ones the Storage page words.
func transcriptReason(name string) string {
	if name == "queued_inbox" {
		return seam.StorageSkipQueuedMessage
	}
	return name
}
