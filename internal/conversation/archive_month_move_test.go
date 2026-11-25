package conversation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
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
	// This conversation has no saved messages, so legacy migration must use
	// the archive time even if its transcript has an older creation date.
	lastYear := time.Now().AddDate(-1, 0, 0)
	if err := os.Chtimes(filepath.Join(files.archiveRoot(), name), lastYear, lastYear); err != nil {
		t.Fatal(err)
	}
	month = jobfiles.MonthOf(lastYear)
	flatSummary := filepath.Join(files.archiveRoot(), summaryFolder, strings.TrimSuffix(filepath.Base(archived), ".jsonl")+".json")
	if err := os.Remove(flatSummary); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	report, err := s.MoveArchiveIntoMonths(ctx)
	if err != nil || report.Moved != 1 || report.Failed != 0 {
		t.Fatalf("move report %+v: %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(files.archiveRoot(), month, name)); err != nil {
		t.Fatalf("not filed into %s: %v", month, err)
	}
	if again, err := s.MoveArchiveIntoMonths(ctx); err != nil || again.Moved != 0 || again.AlreadyMonthly != 1 {
		t.Fatalf("second move report %+v: %v", again, err)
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

func TestArchiveMonthDeleteKeepsRestoredConversation(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	cmd := seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "operator"}
	if _, err := s.ArchiveConversation(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	month := filepath.Base(filepath.Dir(mustArchivePath(t, files, string(from.ConversationID))))
	if _, err := s.UnarchiveConversation(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	cmd.ArchiveMonth = month
	var refusal seam.TypedError
	if _, err := s.DeleteConversation(ctx, cmd); !errors.As(err, &refusal) || refusal.Code != seam.CodeArchiveDeleteKept {
		t.Fatalf("delete from stale archived list: %v", err)
	}
	if _, err := conversationFactsFrom(ctx, files, from.ConversationID); err != nil {
		t.Fatalf("restored conversation is no longer readable: %v", err)
	}
}
