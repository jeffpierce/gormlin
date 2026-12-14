package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retainedRolloverCoordinate(t *testing.T, files *TranscriptFiles, name string) seam.ConversationCoordinate {
	t.Helper()
	c := seam.ConversationCoordinate{ConversationID: seam.OpaqueID(name), StandingAgentID: "agent", HeadID: seam.OpaqueID(name + "-head")}
	ctx := context.Background()
	if err := files.AppendFact(ctx, name, factRoot, ConversationRoot{StandingAgentID: "agent"}); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, name, factHead, makeHead(name, string(c.HeadID), 0, "", time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRetainedRolloverSettlesFromArchivedPredecessor(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	parent, err := createRootWithTitleSource(ctx, "agent", "Parent", "manual")
	if err != nil {
		t.Fatal(err)
	}
	choice := liveModelChoice{effort: "high", window: "compact", revision: 7}
	if err = storeConversationChoice(ctx, parent.ConversationID, choice); err != nil {
		t.Fatal(err)
	}
	succ := seam.ConversationCoordinate{ConversationID: "successor", StandingAgentID: parent.StandingAgentID, HeadID: "successor-head"}
	fact := rolloverFact{View: seam.ContextRollover{CommandID: "link", Phase: "committed", Predecessor: parent, Successor: &succ, UpdatedAt: time.Now().UTC()}, Title: "continued", TitleSource: "manual"}
	if err = s.transcriptFiles.AppendFact(ctx, string(succ.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	if err = s.transcriptFiles.moveToArchive(string(parent.ConversationID)); err != nil {
		t.Fatal(err)
	}
	archivedPath, err := s.transcriptFiles.archivePath(string(parent.ConversationID))
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(archivedPath + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(archivedPath + gzSuffix)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("archived predecessor changed: %v", err)
	}
	got, found, err := loadConversationChoice(ctx, succ.ConversationID)
	if err != nil || !found || got.effort != choice.effort || got.window != choice.window || got.revision != choice.revision {
		t.Fatalf("inherited archived choice: %+v found=%v err=%v", got, found, err)
	}
}

func TestRetainedRolloverDestinationsAcrossArchive(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	if err = s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	a := retainedRolloverCoordinate(t, s.transcriptFiles, "destinations-a")
	b := retainedRolloverCoordinate(t, s.transcriptFiles, "destinations-b")
	c := retainedRolloverCoordinate(t, s.transcriptFiles, "destinations-c")
	retainedRolloverLink(t, s.transcriptFiles, "destinations-ab", a, b)
	retainedRolloverLink(t, s.transcriptFiles, "destinations-bc", b, c)
	if err = s.transcriptFiles.moveToArchive(string(b.ConversationID)); err != nil {
		t.Fatal(err)
	}
	if err = s.rebuildCommittedRollovers(ctx, s.transcriptFiles); err != nil {
		t.Fatal(err)
	}
	destinations, err := s.InboxConversations(ctx, a)
	if err != nil || len(destinations) != 3 || destinations[0].ConversationID != a.ConversationID || destinations[1].ConversationID != b.ConversationID || destinations[2].ConversationID != c.ConversationID {
		t.Fatalf("historical destinations=%+v err=%v", destinations, err)
	}
	if _, err = s.ResolveInboxDestination(ctx, a); err == nil {
		t.Fatal("active delivery silently traversed an archived successor")
	}
}

func retainedRolloverLink(t *testing.T, files *TranscriptFiles, command string, from, to seam.ConversationCoordinate) {
	t.Helper()
	fact := rolloverFact{View: seam.ContextRollover{CommandID: seam.OpaqueID(command), Phase: "committed", Predecessor: from, Successor: &to}}
	if err := files.AppendFact(context.Background(), string(to.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
}

func TestRetainedRolloverArchivedSuccessorRebuild(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := retainedRolloverCoordinate(t, files, "a")
	b := retainedRolloverCoordinate(t, files, "b")
	c := retainedRolloverCoordinate(t, files, "c")
	retainedRolloverLink(t, files, "ab", a, b)
	retainedRolloverLink(t, files, "bc", b, c)
	if err = files.moveToArchive("b"); err != nil {
		t.Fatal(err)
	}
	isolateRolloverHub(t)
	pending := &rolloverRecord{view: seam.ContextRollover{CommandID: "pending", Phase: "started", Predecessor: seam.ConversationCoordinate{ConversationID: "unrelated"}}}
	hub.mu.Lock()
	hub.rollovers["pending"] = pending
	hub.rolloverOrder = []seam.OpaqueID{"pending"}
	hub.mu.Unlock()
	s := &Store{log: slog.Default()}
	if err = s.rebuildCommittedRollovers(context.Background(), files); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]seam.OpaqueID{{"a", "b"}, {"b", "c"}} {
		got, err := s.ReadContextSuccessor(context.Background(), pair[0])
		if err != nil || got.Successor == nil || got.Successor.ConversationID != pair[1] {
			t.Fatalf("successor %s: %+v %v", pair[0], got, err)
		}
	}
	hub.mu.Lock()
	gotPending := hub.rollovers["pending"]
	hub.mu.Unlock()
	if gotPending != pending {
		t.Fatal("unrelated pending intent changed")
	}
	archive, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	if found, err := archive.hasFact("b", factRollover); err != nil || !found {
		t.Fatalf("archived rollover missing: %v %v", found, err)
	}
}
