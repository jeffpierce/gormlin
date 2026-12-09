package conversation

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveMonthMoveRetiresSidecarAndPreservesCanonicalArchive(t *testing.T) {
	ctx := context.Background()
	s, from, files := sweepTarget(t)
	id := string(from.ConversationID)
	active, _, err := files.path(id)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	if err := files.moveToArchive(id); err != nil {
		t.Fatal(err)
	}
	monthly := mustArchivePath(t, files, id)
	before, err := archiveDigest(monthly + gzSuffix)
	if err != nil {
		t.Fatal(err)
	}
	flat := filepath.Join(files.archiveRoot(), filepath.Base(monthly))
	if err := os.WriteFile(flat, canonical, 0600); err != nil {
		t.Fatal(err)
	}
	owned := []string{
		transcriptSidecarPath(flat), sidecarIntentPath(flat), flat + ".idx.generation.pages",
		flat + ".idx.generation.pages.backing",
	}
	for _, name := range owned {
		if err := os.WriteFile(name, []byte("sidecar fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := s.MoveArchiveIntoMonths(ctx)
	if err != nil || report.Moved != 1 || report.Failed != 0 {
		t.Fatalf("archive month move report %+v: %v", report, err)
	}
	for _, name := range owned {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Errorf("old sidecar file remains at %s: %v", name, err)
		}
	}
	got := mustArchivePath(t, files, id)
	if got != monthly {
		t.Fatalf("canonical archive result moved to %s, want %s", got, monthly)
	}
	after, err := archiveDigest(got + gzSuffix)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("canonical archive bytes changed across month move: %v", err)
	}
}
