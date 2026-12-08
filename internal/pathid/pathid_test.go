package pathid_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

func TestCoversFollowsALinkedRootAndKeepsAMissingTail(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !pathid.Covers(link, filepath.Join(real, "new", "file.txt")) {
		t.Fatal("a rule saved through a link does not cover the resolved path")
	}
	if pathid.Covers(link, filepath.Join(base, "realother", "x")) {
		t.Fatal("a sibling with a shared prefix was covered")
	}
	resolved, err := pathid.ResolveLenient(filepath.Join(link, "missing", "x"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(real)
	if resolved != filepath.Join(want, "missing", "x") {
		t.Fatalf("ResolveLenient=%q", resolved)
	}
}

func TestFinalPathNamesTheOpenedFile(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "a.txt")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	final, err := pathid.FinalPath(f)
	if err == pathid.ErrUnsupported {
		t.Skip("no final path on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(path)
	if final != want {
		t.Fatalf("FinalPath=%q want %q", final, want)
	}
}

// Two folders whose names differ only in case are two folders where the file
// system tells cases apart: a rule on one never covers the other, whatever a
// case-folded comparison of the spellings says.
func TestCoversNeverTakesASpellingMatchForTheSameFolder(t *testing.T) {
	base := caseSensitiveDir(t)
	upper, lower := filepath.Join(base, "Notes"), filepath.Join(base, "notes")
	for _, dir := range []string{upper, lower} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if pathid.Covers(upper, filepath.Join(lower, "a.txt")) || pathid.Covers(lower, filepath.Join(upper, "new", "b.txt")) {
		t.Fatal("a folder covered its differently cased sibling")
	}
	if !pathid.Covers(upper, filepath.Join(upper, "a.txt")) || !pathid.Covers(upper, filepath.Join(upper, "new", "b.txt")) {
		t.Fatal("a folder did not cover its own files")
	}
	// A folder that does not exist yet is compared exactly.
	if pathid.Covers(filepath.Join(base, "Missing"), filepath.Join(base, "missing", "x")) {
		t.Fatal("a missing folder covered a differently cased path")
	}
}
