package storagesweep

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSweepNowJoinsARunningPassAndGivesUpWithItsContext(t *testing.T) {
	e := newEnv(t)
	e.settings.gate, e.settings.entered = make(chan struct{}), make(chan struct{}, 4)
	first := make(chan seam.StorageSweepReply, 1)
	go func() { r, _ := e.sw.SweepNow(context.Background()); first <- r }()
	<-e.settings.entered
	second := make(chan seam.StorageSweepReply, 1)
	go func() { r, _ := e.sw.SweepNow(context.Background()); second <- r }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := e.sw.SweepNow(ctx); err == nil {
		t.Fatal("a request whose context ended kept waiting")
	}
	close(e.settings.gate)
	<-first
	<-second
	if n := strings.Count(e.logs.String(), "storage sweep started"); n != 1 {
		t.Fatalf("%d passes ran, want 1 shared pass:\n%s", n, e.logs.String())
	}
}

func TestTranscriptsGoThroughTheStoresOwnArchive(t *testing.T) {
	e := newEnv(t)
	e.ts.candidates = []conversation.ArchiveCandidate{
		{ConversationID: "idle"}, {ConversationID: "tab", OpenInTab: true}, {ConversationID: "inbox", QueuedInbox: true},
		{ConversationID: "raced"}, {ConversationID: "broken"}, {ConversationID: "unchecked", CheckErr: errBoom}, {ConversationID: "unverified", Unverified: true},
	}
	e.ts.results["raced"] = &conversation.ArchiveBusyError{ConversationID: "raced", Reasons: []string{"running"}}
	e.ts.results["broken"] = errBoom
	r := e.sweep()
	row := kindRow(t, r, "transcript")
	if row.Archived != 1 || row.Failed != 2 || skipped(row, "unverified") != 1 || row.BytesBefore != 1000 || row.BytesAfter != 100 ||
		skipped(row, seam.StorageSkipOpenInTab) != 1 || skipped(row, seam.StorageSkipQueuedMessage) != 1 || skipped(row, "running") != 1 {
		t.Fatalf("transcript row: %+v", row)
	}
	if len(e.ts.archived) != 1 || e.ts.archived[0] != "idle" {
		t.Fatalf("archived: %v", e.ts.archived)
	}
	if want := e.now.Add(-7 * day); !e.ts.idleBefore.Equal(want) || !e.ts.passedIdle.Equal(want) {
		t.Fatalf("idle cutoff %v (archive call got %v), want %v", e.ts.idleBefore, e.ts.passedIdle, want)
	}
	// One conversation that could not be checked is a WARN for that one and the list went on past it.
	if logs := e.logs.String(); !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "id=unchecked") {
		t.Fatalf("no WARN for the conversation that could not be checked:\n%s", logs)
	}
}

func TestArchivedConversationsAreDeletedOnlyAfterTheirArchiveAgeAndOnlyWhenAThresholdIsSet(t *testing.T) {
	e := newEnv(t)
	e.ts.stored = []conversation.ArchivedTranscript{
		{ConversationID: "old", ArchivedAt: e.now.Add(-40 * day)}, {ConversationID: "recent", ArchivedAt: e.now.Add(-5 * day)},
		{ConversationID: "legacy"}, {ConversationID: "refused", ArchivedAt: e.now.Add(-90 * day)},
	}
	e.ts.deleteErr["refused"] = errBoom
	if r := e.sweep(); r.Deleted != 0 || len(e.ts.deleted) != 0 {
		t.Fatalf("a delete threshold of 0 deleted a conversation: %+v", r)
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedTranscriptsAfterDays: 30})
	r := e.sweep()
	row := kindRow(t, r, "transcript")
	if len(e.ts.deleted) != 1 || e.ts.deleted[0] != "old" || row.Deleted != 1 || row.Failed != 1 || skipped(row, skipArchiveAgeUnknown) != 1 {
		t.Fatalf("deleted %v: %+v", e.ts.deleted, row)
	}
	if want := e.now.Add(-30 * day); !e.ts.deleteCut.Equal(want) {
		t.Fatalf("delete cutoff %v, want %v", e.ts.deleteCut, want)
	}
}

func TestSizesCountEachArea(t *testing.T) {
	e := newEnv(t)
	put := func(rel string, n int) {
		path := filepath.Join(e.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("jobs/a.json", 10)
	put("jobs/a.log", 100)
	put("jobs/a.actions/x", 5)
	put("jobs/archive/b.json", 1000)
	put("jobs/archive/b.log", 1000)
	put("transcripts/c.jsonl", 20000)
	put("transcripts/archive/gen-1.jsonl.gz", 300000)
	put("transcripts/archive/expanded/gen-1.jsonl", 9000000)
	s, err := e.sw.Sizes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.ArchiveExpandedTemp.Bytes != 9000000 || s.ArchiveExpandedTemp.Files != 1 {
		t.Fatalf("the temporary expanded copies are reported on their own: %+v", s)
	}
	if s.JobEnvelopes.Bytes != 15 || s.JobEnvelopes.Files != 2 || s.JobLogs.Bytes != 100 || s.Transcripts.Bytes != 20000 || s.Archive.Bytes != 302000 || s.Archive.Files != 3 {
		t.Fatalf("sizes: %+v", s)
	}
}

func TestRunDoesAScheduledPassAndStopsWithItsContext(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(25 * time.Hour)
	sw, err := New(Config{Context: context.Background(), Jobs: e.jobs, Files: e.homes.Files, Lifecycle: e.life, Owed: e.cmd, Children: e.children, Transcripts: e.ts,
		Settings: e.settings, Log: slog.New(slog.NewTextHandler(e.logs, nil)), Now: func() time.Time { return e.now }, FirstDelay: 20 * time.Millisecond, Every: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { sw.Run(ctx); close(stopped) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(e.logs.String(), "storage sweep finished") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !e.archived("a") || !strings.Contains(e.logs.String(), "trigger=scheduled") {
		t.Fatalf("the scheduled pass did not run:\n%s", e.logs.String())
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
}
