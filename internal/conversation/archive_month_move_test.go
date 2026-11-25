package conversation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Ruling gormlin:198: an archived chat lies in the month folder of its last activity; one an earlier version left
// flat is listed where it is and filed into its month at the next start; a month folder deleted by hand just leaves
// the list.
func TestArchivedChatIsFiledByMonthAndAMonthFolderCanBeDeletedByHand(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	if _, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	id := string(from.ConversationID)
	archived := mustArchivePath(t, files, id)
	month := filepath.Base(filepath.Dir(archived))
	if filepath.Dir(filepath.Dir(archived)) != files.archiveRoot() || len(month) != len("2026-11") {
		t.Fatalf("archived into %s, want a month folder of %s", archived, files.archiveRoot())
	}
	list, err := s.ListArchivedConversationPage(ctx, "")
	if err != nil || len(list.Conversations) != 1 || list.Conversations[0].Month != month || list.Conversations[0].ArchivedAt == "" {
		t.Fatalf("archived list: %+v %v", list.Conversations, err)
	}
	// Put it back flat, as an earlier version archived it.
	name := filepath.Base(archived) + gzSuffix
	if err := os.Rename(archived+gzSuffix, filepath.Join(files.archiveRoot(), name)); err != nil {
		t.Fatal(err)
	}
	if list, err = s.ListArchivedConversationPage(ctx, ""); err != nil || len(list.Conversations) != 1 {
		t.Fatalf("a flat archived chat is not listed: %+v %v", list.Conversations, err)
	}
	report, err := s.MoveArchiveIntoMonths(ctx)
	if err != nil || report.Moved != 1 || report.Failed != 0 {
		t.Fatalf("move report %+v: %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(files.archiveRoot(), month, name)); err != nil {
		t.Fatalf("not filed into %s: %v", month, err)
	}
	if list, err = s.ListArchivedConversationPage(ctx, ""); err != nil || len(list.Conversations) != 1 || list.Conversations[0].Month != month {
		t.Fatalf("archived list after the move: %+v %v", list.Conversations, err)
	}
	if err := os.RemoveAll(filepath.Join(files.archiveRoot(), month)); err != nil { // a person deletes the month by hand
		t.Fatal(err)
	}
	if list, err = s.ListArchivedConversationPage(ctx, ""); err != nil || len(list.Conversations) != 0 {
		t.Fatalf("archived list after the month was deleted: %+v %v", list.Conversations, err)
	}
	if got, err := s.ArchivedTranscripts(ctx); err != nil || len(got) != 0 {
		t.Fatalf("archived transcripts after the month was deleted: %+v %v", got, err)
	}
}
