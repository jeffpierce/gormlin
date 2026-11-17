package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) mark() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

// firstSince is the first line written after mark that contains key.
func (b *lockedBuffer) firstSince(mark int, key string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range strings.Split(b.buf.String()[mark:], "\n") {
		if strings.Contains(line, key) {
			_, rest, _ := strings.Cut(line, "msg=")
			return rest
		}
	}
	return "(no line)"
}

// TestReadCostAtProfileSize times the Board's worker roster refresh (every
// page) and the conversation list read against a profile-sized data root
// (profile_size_fixture_test.go): each first after the store opens, again with
// nothing changed, and after one change written through the store.
//
//	go test -count=1 -run TestReadCostAtProfileSize -v ./internal/conversation
func TestReadCostAtProfileSize(t *testing.T) {
	// Opt-in, and the data is written once: ordinary test runs must not write
	// 260 MB of files, and a run that asks for this measurement reuses the
	// data root an earlier run left in the named folder.
	root := os.Getenv("GORMLIN_PROFILE_SIZE_ROOT")
	if root == "" {
		t.Skip("set GORMLIN_PROFILE_SIZE_ROOT to a folder; a 260 MB data root is written there once and reused")
	}
	started := time.Now()
	transcriptBytes := profileRootOnce(t, root)
	t.Logf("fixture: %d job files, %d transcripts (%.1f MB) written in %s", profileChildJobs+profileOtherJobs, profileTranscripts,
		float64(transcriptBytes)/(1<<20), time.Since(started).Round(time.Millisecond))
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Settings.Write(sectionStandingRoutes, map[string]string{StandingAgentID: profileConversationID(0)}); err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	s := NewStore(h, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	board := func(label string) []seam.WorkerRosterRow {
		t.Helper()
		began, cursor, pages, mark := time.Now(), "", 0, logs.mark()
		var rows []seam.WorkerRosterRow
		for {
			page, err := s.ReadWorkerRoster(ctx, "p", "", cursor, 30)
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			rows, pages = append(rows, page.Rows...), pages+1
			if page.NextCursor == "" {
				break
			}
			cursor = page.NextCursor
		}
		t.Logf("roster %-22s %4d rows in %d pages: %8.1f ms; first page: %s", label, len(rows), pages,
			float64(time.Since(began).Microseconds())/1000, logs.firstSince(mark, "worker roster read"))
		if len(rows) != profileChildJobs {
			t.Fatalf("%s: %d rows, want %d", label, len(rows), profileChildJobs)
		}
		return rows
	}
	catalog := func(label string) []seam.ConversationCatalogEntry {
		t.Helper()
		began, cursor, mark := time.Now(), "", logs.mark()
		var rows []seam.ConversationCatalogEntry
		for {
			page, err := s.QueryConversations(ctx, seam.ConversationCatalogQuery{Limit: 100, Cursor: cursor})
			if err != nil {
				t.Fatalf("%s: %v", label, err)
			}
			rows = append(rows, page.Conversations...)
			if page.NextCursor == nil {
				break
			}
			cursor = *page.NextCursor
		}
		t.Logf("catalog %-21s %4d rows: %8.1f ms; %s", label, len(rows), float64(time.Since(began).Microseconds())/1000,
			logs.firstSince(mark, "catalog read"))
		if len(rows) != profileTranscripts {
			t.Fatalf("%s: %d rows, want %d", label, len(rows), profileTranscripts)
		}
		return rows
	}

	board("cold")
	board("unchanged")
	changed := profileChildJobID(7)
	job, err := h.Jobs.Read(changed)
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateFailed, "the worker stopped"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	for _, row := range board("after one job write") {
		if row.WorkOriginID == seam.OpaqueID(changed) && row.State != seam.WorkerRosterFailed {
			t.Fatalf("changed job shows %s, want %s", row.State, seam.WorkerRosterFailed)
		}
	}

	catalog("cold")
	catalog("unchanged")
	turned := profileConversationID(10)
	before := catalog("before turn")
	appended := time.Now()
	if err = appendProfileTurn(s.transcriptFiles, turned, int64(profileTurns(10))+1); err != nil {
		t.Fatal(err)
	}
	t.Logf("one turn appended to %s through the transcript store in %.1f ms", turned, float64(time.Since(appended).Microseconds())/1000)
	after := catalog("after one turn")
	if after[0].ConversationID != seam.OpaqueID(turned) || !after[0].UpdatedAt.After(before[0].UpdatedAt) {
		t.Fatalf("the conversation that took a turn is not first: %s at %s", after[0].ConversationID, after[0].UpdatedAt)
	}
	for _, row := range before {
		if row.ConversationID == seam.OpaqueID(turned) && after[0].MessageCount != row.MessageCount+2 {
			t.Fatalf("message count %d after one turn, was %d", after[0].MessageCount, row.MessageCount)
		}
	}
}

// appendProfileTurn commits one turn through the transcript store's own
// append path: both message bodies, then the result that publishes them.
func appendProfileTurn(files *TranscriptFiles, conversation string, generation int64) error {
	ctx := context.Background()
	op := fmt.Sprintf("op-%s-%d", conversation, generation)
	userID := fmt.Sprintf("msg-u-%s-%d", conversation, generation)
	for _, body := range []struct{ role, id string }{{"user", userID}, {"assistant", "msg-a-" + op}} {
		content, _ := json.Marshal(seam.Content{Blocks: []seam.ContentBlock{{Type: "text", Text: "one more turn"}}})
		if _, _, err := files.AppendMessage(ctx, Message{MessageID: body.id, ConversationID: conversation, Content: content}, generation, body.role, op); err != nil {
			return err
		}
	}
	result, _ := json.Marshal(map[string]any{"conversation_id": conversation, "operation_id": op, "conversation_head_id": fmt.Sprintf("head-%d-%s", generation, conversation),
		"conversation_generation": generation, "message_id": userID, "outcome": "completed"})
	_, err := files.AppendResult(ctx, conversation, op, generation, result, nil, nil)
	return err
}
