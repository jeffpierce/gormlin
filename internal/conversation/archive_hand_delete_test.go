package conversation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Ruling gormlin:198: a person may delete or half-copy archived chats by hand. The archived list keeps listing
// every readable chat, and the summary a hand-deleted chat leaves behind is removed by the sweep's call.
func TestArchivedListAndSummariesSurviveHandEdits(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	if _, err := s.ArchiveForStorageSweep(ctx, from.ConversationID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	broken := filepath.Join(files.archiveRoot(), transcriptFileName("half-copied")+gzSuffix)
	if err := os.WriteFile(broken, []byte("not gzip at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListArchivedConversationPage(ctx, "")
	if err != nil || len(list.Conversations) != 1 || list.Conversations[0].ConversationID != from.ConversationID {
		t.Fatalf("archived list with a half-copied chat: %+v %v", list.Conversations, err)
	}
	legacy, err := json.Marshal(conversationCursor{Revision: 1, UpdatedAt: time.Now().Format(time.RFC3339Nano), ConversationID: from.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	list, err = s.ListArchivedConversationPage(ctx, base64.RawURLEncoding.EncodeToString(legacy))
	if err != nil || !list.CursorReset || len(list.Conversations) != 1 || list.Conversations[0].ConversationID != from.ConversationID {
		t.Fatalf("archive did not restart from the first page: %+v %v", list, err)
	}
	summary := filepath.Join(filepath.Dir(mustArchivePath(t, files, string(from.ConversationID))), summaryFolder, "gen-"+hexOf(string(from.ConversationID))+".json")
	if _, err := os.Stat(summary); err != nil {
		t.Fatalf("the archived chat has no saved summary to leave behind: %v", err)
	}
	if err := os.Remove(mustArchivePath(t, files, string(from.ConversationID)) + gzSuffix); err != nil {
		t.Fatal(err)
	}
	if removed, err := s.RemoveLeftoverArchiveSummaries(ctx); err != nil || removed != 1 {
		t.Fatalf("leftover summaries removed %d: %v", removed, err)
	}
	if _, err := os.Stat(summary); !os.IsNotExist(err) {
		t.Fatalf("the leftover summary is still there: %v", err)
	}
	if list, err = s.ListArchivedConversationPage(ctx, ""); err != nil || len(list.Conversations) != 0 {
		t.Fatalf("archived list after the hand delete: %+v %v", list.Conversations, err)
	}
}

func hexOf(id string) string {
	name := transcriptFileName(id)
	return name[len("gen-") : len(name)-len(".jsonl")]
}
