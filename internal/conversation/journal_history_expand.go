package conversation

import (
	"context"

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

// captureHistoryEntry uses the exact publication entry, even for a legacy
// copied pair published by a head fact.
func (f *TranscriptFiles) captureHistoryEntry(ctx context.Context, attachment seam.ConversationAttachment, entryID string) (historySnapshot, error) {
	return captureIndexedHistoryEntry(ctx, f, attachment, entryID)
}

func captureIndexedHistoryEntry(ctx context.Context, source transcriptIndexReader, attachment seam.ConversationAttachment, entryID string) (out historySnapshot, err error) {
	read, finish, err := openHistoryIndex(ctx, source, string(attachment.ConversationID), "history_entry", "expand", transcriptIndexTolerant)
	defer func() { finish(&err, out.base); out.read, out.readID = read.stats(), read.readID }()
	if err != nil {
		return out, err
	}
	loc, found, err := read.locate(ctx, entryID)
	if err != nil {
		return out, err
	}
	if !found {
		return out, historyEntryMissing()
	}
	out.base = historyCursor{SnapshotLine: read.snapshot.Binding.LastOrdinal, BeforeLine: loc.Ordinal + 1}
	index, err := searchHistory(read.root.Groups, func(i int) (historyIndexGroup, error) { return read.group(ctx, i) },
		func(g historyIndexGroup) bool { return g.Publisher.Ordinal < loc.Ordinal })
	if err != nil {
		return out, err
	}
	if index == read.root.Groups {
		return out, historyEntryMissing()
	}
	group, err := read.group(ctx, index)
	if err != nil {
		return out, err
	}
	if group.Publisher.EntryID != entryID {
		return out, historyEntryMissing()
	}
	body, err := read.loadGroup(ctx, group)
	if err != nil {
		return out, err
	}
	out.groups = []historyGroup{body}
	return out, nil
}
