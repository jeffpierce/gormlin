package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func sweepTarget(t *testing.T) (*Store, seam.ConversationCoordinate, *TranscriptFiles) {
	t.Helper()
	s, from, _ := rehomeFixture(t)
	files, err := s.archiveFiles()
	if err != nil {
		t.Fatal(err)
	}
	return s, from, files
}

func leftovers(t *testing.T, files *TranscriptFiles) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(files.archiveRoot(), ".*.tmp"))
	return found
}

// The busy checks run again under the archive locks, right before the compressed copy is renamed into place, and
// cover what happens after the first look: a tab opened, a message queued, the transcript appended to. Each of these
// is done in the instant after the compression, when no lock is held; none may be archived and nothing may be left behind.
func TestStorageSweepArchiveLooksAgainUnderTheLocks(t *testing.T) {
	cases := map[string]struct {
		change func(t *testing.T, s *Store, c seam.ConversationCoordinate, path string)
		reason string
	}{
		"tab opened": {func(t *testing.T, s *Store, c seam.ConversationCoordinate, _ string) {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			if err := hub.writeWindowLocked(windowEntry{WindowID: "w", Tabs: []string{string(c.ConversationID)}}); err != nil {
				t.Fatal(err)
			}
		}, "open_in_tab"},
		"message queued": {func(t *testing.T, s *Store, c seam.ConversationCoordinate, _ string) {
			f := s.flight()
			f.mu.Lock()
			f.inbox["q1"] = &inboxRecord{item: seam.InboxItem{ItemID: "q1", ConversationID: c.ConversationID, State: seam.InboxStatePending}}
			f.mu.Unlock()
		}, "queued_inbox"},
		"transcript appended": {func(t *testing.T, s *Store, c seam.ConversationCoordinate, path string) {
			file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err = file.WriteString("\n"); err != nil {
				t.Fatal(err)
			}
		}, "appended_recently"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, from, files := sweepTarget(t)
			path := filepathOf(files, from.ConversationID)
			archiveCrashHook = func(step string) error {
				if step != "precompressed" {
					return nil
				}
				if !hub.action.TryLock() { // the compression is over and no conversation lock is held yet
					t.Error("the global conversation action lock was held while the sweep compressed")
				} else {
					hub.action.Unlock()
				}
				tc.change(t, s, from, path)
				return nil
			}
			defer func() { archiveCrashHook = nil }()
			_, err := s.ArchiveForStorageSweep(context.Background(), from.ConversationID, time.Time{})
			var busy *ArchiveBusyError
			if !errors.As(err, &busy) || len(busy.Reasons) == 0 || busy.Reasons[0] != tc.reason {
				t.Fatalf("archive = %v, want a busy refusal for %s", err, tc.reason)
			}
			if _, statErr := os.Stat(path); statErr != nil {
				t.Fatalf("the transcript was touched: %v", statErr)
			}
			if _, statErr := os.Stat(mustArchivePath(t, files, string(from.ConversationID)) + gzSuffix); statErr == nil {
				t.Fatal("a compressed archive copy was published for a conversation that is in use")
			}
			if left := leftovers(t, files); len(left) != 0 {
				t.Fatalf("temporary compressed copy left behind: %v", left)
			}
		})
	}
}

// The idle cutoff is part of the check, not only of the listing: a transcript appended to after the cutoff the sweep asked for is not archived.
func TestStorageSweepArchiveRefusesAConversationUsedAfterTheIdleCutoff(t *testing.T) {
	s, from, files := sweepTarget(t)
	_, err := s.ArchiveForStorageSweep(context.Background(), from.ConversationID, time.Now().Add(-time.Hour))
	var busy *ArchiveBusyError
	if !errors.As(err, &busy) || busy.Reasons[0] != "appended_recently" {
		t.Fatalf("archive = %v, want appended_recently", err)
	}
	if _, statErr := os.Stat(filepathOf(files, from.ConversationID)); statErr != nil || len(leftovers(t, files)) != 0 {
		t.Fatalf("transcript touched or a copy left behind: %v %v", statErr, leftovers(t, files))
	}
}

// A conversation whose summary cannot be read has queued messages and open holds nobody knows: it is not archived.
func TestAConversationWithNoSummaryIsUnverifiedNotIdle(t *testing.T) {
	s, from, _ := sweepTarget(t)
	open, err := openConversations()
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.unfinishedWork()
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.archiveCandidate(context.Background(), ArchiveCandidate{ConversationID: from.ConversationID}, nil, open, work)
	if err != nil || !c.Unverified || len(c.BusyReasons()) != 1 || c.BusyReasons()[0] != "unverified" {
		t.Fatalf("candidate with no summary: %+v %v", c, err)
	}
	c, err = s.archiveCandidate(context.Background(), ArchiveCandidate{ConversationID: from.ConversationID}, &transcriptSummary{Unreadable: "bad"}, open, work)
	if err != nil || !c.Unverified {
		t.Fatalf("candidate with an unreadable summary: %+v %v", c, err)
	}
}

func TestDeleteArchivedTranscriptOnlyAfterItsArchiveAgePassed(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	if _, err := s.DeleteArchivedForStorageSweep(ctx, from.ConversationID, cutoff); !errors.Is(err, ErrTranscriptNotArchived) {
		t.Fatalf("an active conversation = %v, want ErrTranscriptNotArchived", err)
	}
	if _, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	gz := mustArchivePath(t, files, string(from.ConversationID)) + gzSuffix
	if _, err := s.DeleteArchivedForStorageSweep(ctx, from.ConversationID, cutoff); !errors.Is(err, ErrTranscriptArchivedRecently) {
		t.Fatalf("a conversation archived just now = %v, want ErrTranscriptArchivedRecently", err)
	}
	rows, err := s.ArchivedTranscripts(ctx)
	if err != nil || len(rows) != 1 || rows[0].ConversationID != from.ConversationID || rows[0].ArchivedAt.IsZero() {
		t.Fatalf("archived listing: %+v %v", rows, err)
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	if err = os.Chtimes(gz, old, old); err != nil {
		t.Fatal(err)
	}
	freed, err := s.DeleteArchivedForStorageSweep(ctx, from.ConversationID, cutoff)
	if err != nil || freed <= 0 {
		t.Fatalf("an archive 40 days old was not deleted: freed %d, %v", freed, err)
	}
	if _, statErr := os.Stat(gz); statErr == nil {
		t.Fatal("the archived transcript is still there")
	}
}
