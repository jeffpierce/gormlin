package assets

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// testLogger returns a discard-by-default logger. Pass w to capture output.
func testLogger(w io.Writer) *slog.Logger {
	if w == nil {
		w = io.Discard
	}
	return slog.New(slog.NewTextHandler(w, nil))
}

// placeholderTree matches the landed embed.go detection logic (a lone
// PLACEHOLDER.txt file, the same marker committed at
// internal/assets/dist/PLACEHOLDER.txt). This leaf was originally verified
// against an overlay stand-in that spelled the marker "PLACEHOLDER"; the
// wave-2 join reconciled the test to the landed spelling.
func placeholderTree() fstest.MapFS {
	return fstest.MapFS{
		"PLACEHOLDER.txt": {Data: []byte("placeholder")},
	}
}

func realTree() fstest.MapFS {
	return fstest.MapFS{
		"index.html":       {Data: []byte("<html>hi</html>")},
		"assets/app.js":    {Data: []byte("console.log('hi')")},
		"assets/style.css": {Data: []byte("body{}")},
	}
}

func TestMaterializePlaceholderRefused(t *testing.T) {
	dataRoot := t.TempDir()
	_, _, err := materializeFS(context.Background(), placeholderTree(), dataRoot, testLogger(nil))
	if err == nil {
		t.Fatal("expected error for placeholder tree, got nil")
	}
	var phErr *PlaceholderError
	if !errors.As(err, &phErr) {
		t.Fatalf("expected *PlaceholderError, got %T: %v", err, err)
	}
	if phErr.Error() == "" {
		t.Fatal("PlaceholderError.Error() returned empty string")
	}
	// Acceptance: the error names the fix.
	if want := "tools/build.ps1"; !strings.Contains(phErr.Error(), want) {
		t.Fatalf("PlaceholderError.Error() = %q, want it to name %q", phErr.Error(), want)
	}
	// Nothing should have been written to dataRoot.
	entries, _ := os.ReadDir(dataRoot)
	if len(entries) != 0 {
		t.Fatalf("expected no writes to dataRoot on placeholder refusal, found %v", entries)
	}
}

func TestMaterializeFirstCallCreates(t *testing.T) {
	dataRoot := t.TempDir()
	tree := realTree()

	folder, hash, err := materializeFS(context.Background(), tree, dataRoot, testLogger(nil))
	if err != nil {
		t.Fatalf("materializeFS: %v", err)
	}
	if hash == "" {
		t.Fatal("expected non-empty content hash")
	}
	if !filepath.IsAbs(folder) {
		t.Fatalf("expected absolute folder path, got %q", folder)
	}
	wantSuffix := filepath.Join("ui", hash[:12])
	if !strings.HasSuffix(folder, wantSuffix) {
		t.Fatalf("folder %q does not end in %q", folder, wantSuffix)
	}

	// Every file must be present and byte-identical.
	for name, f := range tree {
		got, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("read materialized %s: %v", name, err)
		}
		if !bytes.Equal(got, f.Data) {
			t.Fatalf("materialized %s mismatch: got %q want %q", name, got, f.Data)
		}
	}
}

func TestMaterializeSecondCallIdempotent(t *testing.T) {
	dataRoot := t.TempDir()
	tree := realTree()

	folder1, hash1, err := materializeFS(context.Background(), tree, dataRoot, testLogger(nil))
	if err != nil {
		t.Fatalf("first materializeFS: %v", err)
	}

	// Record mtime of a file so we can confirm the second call wrote nothing.
	marker := filepath.Join(folder1, "index.html")
	before, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("stat marker: %v", err)
	}

	var buf bytes.Buffer
	folder2, hash2, err := materializeFS(context.Background(), tree, dataRoot, testLogger(&buf))
	if err != nil {
		t.Fatalf("second materializeFS: %v", err)
	}
	if folder2 != folder1 {
		t.Fatalf("expected same folder, got %q then %q", folder1, folder2)
	}
	if hash2 != hash1 {
		t.Fatalf("expected same hash, got %q then %q", hash1, hash2)
	}
	after, err := os.Stat(marker)
	if err != nil {
		t.Fatalf("stat marker after second call: %v", err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("marker file was rewritten on second call: before %v after %v", before.ModTime(), after.ModTime())
	}
	if got := buf.String(); !strings.Contains(got, "created=false") {
		t.Fatalf("expected receipt log with created=false, got: %s", got)
	}
}

func TestMaterializeUnwritableRootSurfacesError(t *testing.T) {
	// Use a dataRoot path whose parent is actually a file, so MkdirAll for
	// <dataRoot>/ui necessarily fails with a typed, non-nil error rather
	// than being swallowed.
	tmp := t.TempDir()
	blocker := filepath.Join(tmp, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("setup: %v", err)
	}
	dataRoot := filepath.Join(blocker, "data")

	var buf bytes.Buffer
	_, _, err := materializeFS(context.Background(), realTree(), dataRoot, testLogger(&buf))
	if err == nil {
		t.Fatal("expected error for unwritable root, got nil")
	}
	if got := buf.String(); !strings.Contains(got, "error_type") {
		t.Fatalf("expected error log line with error_type, got: %s", got)
	}
}
