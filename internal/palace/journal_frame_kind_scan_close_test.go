//go:build !palacescale

package palace

// journal_frame_kind_scan_close_test.go - Close with the frame-kind scan: an unopened database's state frames are folded, and the ERROR says what is true.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCloseFoldsAnUnopenedDatabasesStateFramesAndScansIt(t *testing.T) {
	ctx := context.Background()
	first, dir, _ := stateTestStore(t)
	if _, err := first.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "mk", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	strength := 0.5
	var ids []int64
	for _, subject := range []string{"one", "two"} {
		r, err := first.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: subject, Database: "other", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject + " body"}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.Memory.ID)
	}
	if _, err := first.MutateGraph(ctx, seam.PalaceGraphMutation{CommandID: "l", Database: "other", Action: "link", SourceID: ids[0], TargetID: ids[1], RelationType: "relates_to", Strength: &strength}); err != nil {
		t.Fatal(err)
	}
	crashed := crashCopy(t, dir)
	if actions := walActions(t, journalPath(crashed, "other")); actions[frameKindGraph] != 1 {
		t.Fatalf("the crash copy's journal: %v", actions)
	}
	// idle since the citation sweep's clean point, so Open loads nothing
	long := time.Now().Add(-time.Hour)
	entries, err := os.ReadDir(crashed)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if err := os.Chtimes(filepath.Join(crashed, e.Name()), long, long); err != nil {
			t.Fatal(err)
		}
	}
	var logs syncBuffer
	second, err := Open(ctx, crashed, "main", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := publishedNow(second, "other"); e != nil {
		t.Fatalf("the database was loaded at Open; the test needs it unopened:\n%s", logs.String())
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	if actions := walActions(t, journalPath(crashed, "other")); len(actions) != 0 {
		t.Fatalf("Close left frames in the unopened database's journal: %v", actions)
	}
	text := logs.String()
	if !strings.Contains(text, `msg="palace close scanned a journal for state frames"`) || !strings.Contains(text, "database=other frames=3 state_frames=1") ||
		!strings.Contains(text, "decoded_bytes=") || strings.Contains(text, "level=ERROR") {
		t.Fatalf("the scan receipt is missing or Close failed:\n%s", tail(text, 3000))
	}
}

func TestCloseSaysWhatIsTrueWhenItCannotParseAJournal(t *testing.T) {
	ctx := context.Background()
	first, dir := createTestStore(t)
	if _, err := first.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "mk", Name: "other"}); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	// a newer build's journal: this build's parseJournal refuses its first frame
	head, err := encodeJournalHeader(journalHeader{Version: journalVersion, Database: "other", LineageID: "lineage"})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := appendJournalFrame(head, journalFrame{Sequence: 1, Database: "other", Action: "frobnicate", Memory: Memory{ID: 1}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "other.gob.wal")
	if err := os.WriteFile(path, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	var logs syncBuffer
	second, err := Open(ctx, dir, "gormlin", slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	err = second.Close()
	if err == nil || !strings.Contains(err.Error(), `close checkpoint of "other"`) || !strings.Contains(err.Error(), "journal frame action or memory identity is invalid") {
		t.Fatalf("Close error = %v", err)
	}
	var line string
	for _, l := range strings.Split(logs.String(), "\n") {
		if strings.Contains(l, `msg="palace close left state frames in a journal"`) {
			line = l
		}
	}
	if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "stage=read_journal") || !strings.Contains(line, "this build cannot parse this journal") ||
		strings.Contains(line, "refuses this database until") {
		t.Fatalf("the ERROR does not say that this build could not parse the journal:\n%s", line)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, newer) {
		t.Fatal("Close changed a journal it could not parse")
	}
	for _, stage := range []string{closeStageCheckpoint, closeStageVerify} {
		if effect := closeCheckpointEffect(stage); !strings.Contains(effect, "the wave 2 build refuses this database until this build opens and closes cleanly") ||
			strings.Contains(effect, "cannot parse") {
			t.Fatalf("effect for %s: %s", stage, effect)
		}
	}
}
