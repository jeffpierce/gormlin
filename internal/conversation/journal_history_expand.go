package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// readHistoryEntry answers the history request that names one item: the page
// that carried it shortened its long tool results, and the operator asked for
// that item in full. The reply is the same item as the page projects it, with
// every result and the page's other conventions (no duplicate Response), and
// no older cursor.
func (s *Store) readHistoryEntry(ctx context.Context, request seam.ConversationHistoryRequest) (seam.ConversationHistoryPage, error) {
	attachment, err := historyAttachment(request.Endpoint, request.ConversationID, "")
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	snapshot, err := files.captureHistoryEntry(ctx, attachment, request.ExpandEntryID)
	if err != nil {
		return seam.ConversationHistoryPage{}, err
	}
	snapshot.full = true
	return s.historyPage(attachment.ConversationID, snapshot)
}

func historyEntryMissing() error {
	return journalError(seam.CodeProtocolUnqualified, "history_entry_missing", "That part of the conversation could not be found in the saved history. Refresh this conversation to try again.")
}

// captureHistoryEntry selects the one group an entry id names, from the line
// index when it can answer and from the parsed transcript otherwise.
func (f *TranscriptFiles) captureHistoryEntry(ctx context.Context, attachment seam.ConversationAttachment, entryID string) (historySnapshot, error) {
	var out historySnapshot
	if err := ctx.Err(); err != nil {
		return out, err
	}
	conversationID := string(attachment.ConversationID)
	began := time.Now()
	defer f.lockConv(conversationID, "history_entry")()
	session, cause, err := f.openTail(conversationID)
	if err != nil {
		return out, err
	}
	if session != nil {
		defer session.file.Close()
		var declined string
		if out, declined, err = session.entryGroup(ctx, entryID); err != nil || declined == "" {
			out.read.ms = time.Since(began).Milliseconds()
			return out, err
		}
		cause = declined
		logTailDeclined(conversationID, declined, time.Since(began))
	}
	out, err = f.parsedEntry(ctx, conversationID, entryID)
	out.read = historyReadStats{source: "parse", cause: cause, ms: time.Since(began).Milliseconds()}
	return out, err
}

// entryGroup is the group published by the result line with this entry id.
func (s *tailSession) entryGroup(ctx context.Context, entryID string) (historySnapshot, string, error) {
	var out historySnapshot
	pos := s.ix.byEntry[entryID]
	if pos == 0 || s.ix.env(pos).kind != "result" {
		return out, "", historyEntryMissing()
	}
	page, err := s.reader.walk(ctx, pos, len(s.ix.lines), 1, 1<<62, false, false)
	if err != nil {
		declined, err := declineOrError(err)
		return out, declined, err
	}
	if len(page.groups) != 1 || page.groups[0].line.EntryID != entryID {
		return out, "", historyEntryMissing()
	}
	out.groups = page.groups
	out.read = historyReadStats{source: "tail", indexMS: s.indexMS, fileBytes: s.ix.end, fileLines: len(s.ix.lines),
		decodedLines: s.reader.decoded, decodedBytes: s.reader.decodedBytes}
	return out, "", nil
}

func (f *TranscriptFiles) parsedEntry(ctx context.Context, conversationID, entryID string) (historySnapshot, error) {
	var out historySnapshot
	state, _, transcriptID, err := f.state(conversationID)
	if err != nil {
		return out, err
	}
	pos := 0
	for i, line := range state.ordered {
		if line.EntryID == entryID {
			pos = i + 1
			break
		}
	}
	if pos == 0 || state.ordered[pos-1].Kind != "result" {
		return out, historyEntryMissing()
	}
	fold := state.committedOf(conversationID)
	if fold.err != nil {
		return out, fold.err
	}
	cursor := newHistoryCursor("", transcriptID, state.ordered)
	cursor.BeforeLine = pos + 1
	groups, _, err := selectHistoryGroups(WithHistoryLimit(ctx, 1), state.ordered, fold, state.summaryOf(), cursor, false)
	if err != nil {
		return out, err
	}
	if len(groups) == 0 || groups[len(groups)-1].line.EntryID != entryID {
		return out, historyEntryMissing()
	}
	out.groups = groups[len(groups)-1:]
	return out, nil
}
