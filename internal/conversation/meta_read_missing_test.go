package conversation

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMissingConversationMetaDoesNotLoadAndRosterMarksGone(t *testing.T) {
	s, _ := rosterMetaFixture(t, 1)
	const id = "roster-meta-0000-child"
	path, _, err := s.transcriptFiles.path(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	coldStore(s)
	logs := captureLog(t)
	s.log = slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	files := s.transcriptFiles
	loads := files.loads.Load()
	parsed := files.startParses()
	files.locks.mu.Lock()
	lockEntry := files.locks.entries[id]
	var holderBefore *convHolder
	if lockEntry != nil {
		holderBefore = lockEntry.holder.Load()
	}
	files.locks.mu.Unlock()

	_, err = readConversationMeta(context.Background(), seam.OpaqueID(id))
	var missing *NotFoundError
	if !errors.As(err, &missing) || missing.ConversationID != id {
		t.Fatalf("missing conversation meta error = %v, want NotFoundError for %s", err, id)
	}
	if files.loads.Load() != loads || files.openState(id) != nil {
		t.Fatalf("missing meta loaded/cached state: loads %d -> %d, open=%v", loads, files.loads.Load(), files.openState(id))
	}
	files.locks.mu.Lock()
	lockAfter := files.locks.entries[id]
	var holderAfter *convHolder
	if lockAfter != nil {
		holderAfter = lockAfter.holder.Load()
	}
	files.locks.mu.Unlock()
	if lockAfter != lockEntry || holderAfter != holderBefore {
		t.Fatalf("missing meta changed conversation lock holder: before=%+v after=%+v", holderBefore, holderAfter)
	}
	if after := files.startParses(); after.parsed != parsed.parsed || after.parsedBy["other"] != parsed.parsedBy["other"] {
		t.Fatalf("missing meta changed parse receipt: before=%+v after=%+v", parsed, after)
	}
	if records := logs.records("conversation meta read"); len(records) != 1 || records[0]["path"] != "no_transcript" {
		t.Fatalf("missing meta debug receipt = %v", records)
	}

	rows := readWholeRoster(t, s)
	row, ok := rows[seam.OpaqueID(id)]
	if !ok || !row.ChatGone {
		t.Fatalf("gone child roster row = %+v, present=%t", row, ok)
	}
	if files.loads.Load() != loads || files.openState(id) != nil {
		t.Fatalf("roster gone check loaded/cached state: loads %d -> %d, open=%v", loads, files.loads.Load(), files.openState(id))
	}
	if len(logs.records("conversation: worker roster child chat is gone")) != 1 {
		t.Fatal("roster should log the gone child once per process")
	}
	readWholeRoster(t, s)
	if len(logs.records("conversation: worker roster child chat is gone")) != 1 {
		t.Fatal("re-reading roster logged the gone child more than once")
	}
}

func TestConversationMetaReadsOpenStateBeforeMissingTranscript(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const id = "not-yet-written"
	b := &corpusBuilder{id: id}
	b.start()
	state := &transcriptFileState{byID: make(map[string]transcriptFileLine), ordered: b.lines}
	for _, line := range b.lines {
		state.byID[line.EntryID] = line
	}
	files.putOpen(id, state, 0)
	if _, err := os.Stat(mustTranscriptPath(t, files, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("in-memory transcript unexpectedly exists on disk: %v", err)
	}

	meta, found, err := readMetaFrom(context.Background(), files, id)
	if err != nil || !found || meta.Title != "T" || meta.RootID != id {
		t.Fatalf("open-state meta found=%t meta=%+v err=%v", found, meta, err)
	}
	if files.loads.Load() != 0 || files.openState(id) != state {
		t.Fatalf("open-state meta loads=%d cached=%v; want original open state and no load", files.loads.Load(), files.openState(id))
	}
}

func mustTranscriptPath(t *testing.T, files *TranscriptFiles, id string) string {
	t.Helper()
	path, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	return path
}
