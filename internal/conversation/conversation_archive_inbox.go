package conversation

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// archiveTranscriptView finds the exact retained transcript in either home.
func (s *Store) archiveTranscriptView(id seam.OpaqueID) (*TranscriptFiles, error) {
	files, err := s.archiveFiles()
	if err != nil {
		return nil, err
	}
	active, _, err := files.path(string(id))
	if err != nil {
		return nil, err
	}
	archive, err := files.archivePath(string(id))
	if err != nil {
		return nil, err
	}
	_, activeErr := os.Stat(active)
	plain, gz, archiveErr := archivedForms(archive)
	if activeErr != nil && !errors.Is(activeErr, os.ErrNotExist) {
		return nil, fmt.Errorf("locate active transcript %s: %w", id, activeErr)
	}
	if archiveErr != nil {
		return nil, fmt.Errorf("locate archived transcript %s: %w", id, archiveErr)
	}
	archived := plain || gz
	if activeErr == nil && gz && !plain {
		// A compressed copy left beside the active transcript by an interrupted archive or unarchive:
		// the active one is the conversation's.
		return files, nil
	}
	if activeErr == nil && archived {
		return nil, fmt.Errorf("conversation %s has transcripts in both active and archive homes", id)
	}
	if activeErr != nil && !archived {
		return nil, fmt.Errorf("conversation %s transcript is unavailable in both homes", id)
	}
	if activeErr != nil {
		files, err = files.archiveView()
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}

// restoreConversationInbox puts the saved, unclaimed queued messages of a
// conversation that came back from the archive into the inbox, the way a boot
// restores them: for the operator's review, never as runnable work. Archive
// dropped them from memory; their queue lines travelled with the transcript.
func (s *Store) restoreConversationInbox(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID) int {
	items, err := files.unclaimedInConversation(ctx, string(id))
	if err != nil {
		s.log.Warn("conversation.inbox.unarchive_restore_failed", "module", "conversation", "conversation_id", id,
			"cause", err.Error(), "effect", "its saved queued messages are restored at the next start")
		return 0
	}
	f := s.flight()
	f.mu.Lock()
	restored := 0
	for _, item := range items {
		if _, exists := f.inbox[item.ItemID]; exists || f.inboxSubmissions[item.ItemID] != nil || f.rehomeAttempts[item.ItemID] != nil ||
			f.live[item.ItemID] != nil || f.wakes[item.ItemID] != nil {
			continue
		}
		item.Revision, item.ArrivalSequence = 1, f.nextInboxSequence()
		f.inbox[item.ItemID] = &inboxRecord{item: item, durable: true}
		restored++
	}
	f.mu.Unlock()
	if restored > 0 {
		s.log.Info("conversation.inbox.unarchive_restored", "module", "conversation", "receipt", true, "conversation_id", id,
			"item_count", restored, "effect", "saved queued messages are back for review")
		notifyInbox(id)
	}
	return restored
}
