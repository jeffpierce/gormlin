package assets

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestPublishMaterializedTreeAcceptsExactConcurrentWinner(t *testing.T) {
	bundle := realTree()
	root := t.TempDir()
	target := filepath.Join(root, "content")
	temp := filepath.Join(root, "materialize-loser")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTree(bundle, target); err != nil {
		t.Fatal(err)
	}
	if err := writeTree(bundle, temp); err != nil {
		t.Fatal(err)
	}
	created, _, err := publishMaterializedTree(context.Background(), bundle, temp, target, len(bundle))
	if err != nil || created {
		t.Fatalf("identical installed winner was not accepted: created=%v err=%v", created, err)
	}
}

func TestPublishMaterializedTreePreservesDifferentTarget(t *testing.T) {
	bundle := realTree()
	root := t.TempDir()
	target := filepath.Join(root, "content")
	temp := filepath.Join(root, "materialize-loser")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "index.html"), []byte("keep this"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeTree(bundle, temp); err != nil {
		t.Fatal(err)
	}
	if _, _, err := publishMaterializedTree(context.Background(), bundle, temp, target, len(bundle)); err == nil {
		t.Fatal("different target contents were accepted")
	}
	got, err := os.ReadFile(filepath.Join(target, "index.html"))
	if err != nil || string(got) != "keep this" {
		t.Fatalf("existing target was altered: got=%q err=%v", got, err)
	}
}

func TestVerifyMaterializedTreeRejectsSymlink(t *testing.T) {
	bundle := fstest.MapFS{"index.html": {Data: []byte("expected")}}
	root := t.TempDir()
	target := filepath.Join(root, "content")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("expected"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, "index.html")); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := matchesMaterializedTree(bundle, target, 1); err == nil {
		t.Fatal("target symlink was followed as installed content")
	}
}
