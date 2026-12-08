package conversation

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestArchiveTargetDoesNotHoldActiveCommitLockForArchiveIndex(t *testing.T) {
	ctx := context.Background()
	s, source, files := sweepTarget(t)
	if _, err := s.ArchiveForStorageSweep(ctx, source.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}

	unlock := files.lockCommit(string(source.ConversationID), "test_archive_target")
	defer unlock()
	result := make(chan error, 1)
	go func() {
		facts, archived, err := s.archiveTarget(ctx, files, source.ConversationID)
		if err == nil && (!archived || facts.ConversationID != source.ConversationID) {
			err = errors.New("archive target did not resolve from the archive")
		}
		result <- err
	}()

	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("archive index lookup waited for the active commit lock")
	}
}
