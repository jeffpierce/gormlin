package conversation

import (
	"context"
	"os"
	"testing"
)

// The catalog is the transcript folder: a moved file leaves it and returns.
func TestArchiveMovesTranscriptOutOfAndBackIntoTheCatalog(t *testing.T) {
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, _, _ := files.path("c1")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if ids, _ := files.ConversationIDs(ctx); len(ids) != 1 {
		t.Fatalf("active ids = %v", ids)
	}
	if err := files.moveToArchive("c1"); err != nil {
		t.Fatal(err)
	}
	if ids, _ := files.ConversationIDs(ctx); len(ids) != 0 {
		t.Fatalf("archived conversation still listed: %v", ids)
	}
	view, err := files.archiveView()
	if err != nil {
		t.Fatal(err)
	}
	if ids, _ := view.ConversationIDs(ctx); len(ids) != 1 || ids[0] != "c1" {
		t.Fatalf("archive ids = %v", ids)
	}
	if err := files.moveFromArchive("c1"); err != nil {
		t.Fatal(err)
	}
	if archived, err := files.removeTranscript("c1"); err != nil || archived {
		t.Fatalf("remove active: archived=%v err=%v", archived, err)
	}
	if _, err := files.removeTranscript("c1"); err == nil {
		t.Fatal("deleting a missing transcript must fail")
	}
}
