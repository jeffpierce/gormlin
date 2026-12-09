package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The compatibility API explicitly requests a materialized transcript.
// Read its committed pairs from a single qualified cut, outside the locks.
func (s *Store) loadTranscriptOnce(ctx context.Context, conversationID seam.OpaqueID, site string) (out seam.Transcript, err error) {
	files := s.transcriptFiles
	if files == nil {
		opened, _, err := transcriptFilesForAuthority(ctx, s.homes)
		if err != nil {
			return out, err
		}
		files = opened
	}
	return loadIndexedTranscriptOnce(ctx, files, conversationID, site)
}

func loadIndexedTranscriptOnce(ctx context.Context, files *TranscriptFiles, conversationID seam.OpaqueID, site string) (out seam.Transcript, err error) {
	read, finish, err := openHistoryIndex(ctx, files, string(conversationID), site, "export", transcriptIndexStrict)
	defer func() { finish(&err, historyCursor{}) }()
	if err != nil {
		return out, err
	}
	coord, err := read.coordinate(conversationID)
	if err != nil {
		return out, err
	}
	out.Conversation = seam.Conversation{ConversationID: conversationID, StandingAgentID: coord.StandingAgentID, HeadID: coord.HeadID, Generation: coord.Generation}
	out.Entries = make([]seam.TranscriptEntry, 0, read.root.Pairs)
	for i := 0; i < read.root.Pairs; i++ {
		group, err := read.pair(ctx, i)
		if err != nil {
			return out, err
		}
		entry, err := read.transcriptEntry(ctx, group)
		if err != nil {
			return out, err
		}
		out.Entries = append(out.Entries, entry)
		// Each group and pair page is used in forward order. Keep the
		// current pages only across this intentional full export.
		if i > 0 && i%historyIndexPageSize == 0 {
			clear(read.pages)
			clear(read.pairPages)
		}
	}
	out.Continuation, err = readContinuation(ctx, files, string(conversationID), string(coord.HeadID), int64(coord.Generation))
	if err != nil {
		return seam.Transcript{}, err
	}
	return out, nil
}
