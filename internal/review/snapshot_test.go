package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Exercise the actual Git/filesystem boundary after implementation: an exact
// manifest must exclude unrelated staged work and refuse a later file change.
func TestCapturePreservesExplicitManifestAndDetectsStaleFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	root := t.TempDir()
	ctx := context.Background()
	git := func(args ...string) string {
		t.Helper()
		value, err := gitFixture(ctx, root, args...)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--quiet")
	git("config", "core.autocrlf", "false")
	git("config", "core.filemode", "false")
	write("chosen.txt", "before\n")
	write("unrelated.txt", "original\n")
	git("add", "--", "chosen.txt", "unrelated.txt")
	git("-c", "user.name=Fixture Agent", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "Isolated review boundary fixture\n\nCo-Authored-By: Fixture Agent <fixture@example.invalid>")
	write("chosen.txt", "proposed\n")
	write("unrelated.txt", "unrelated staged edit\n")
	git("add", "--", "unrelated.txt")
	staged := git("diff", "--cached", "--binary")
	snapshot, err := Capture(ctx, root, []string{"chosen.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Files) != 1 || snapshot.Files[0].Path != "chosen.txt" || string(snapshot.Files[0].Before.Content) != "before\n" || string(snapshot.Files[0].After.Content) != "proposed\n" {
		t.Fatalf("manifest did not preserve the exact selected content: %+v", snapshot)
	}
	if snapshot.Digest == "" {
		t.Fatal("snapshot digest missing")
	}
	if err := snapshot.CheckCurrent(ctx); err != nil {
		t.Fatal(err)
	}
	write("chosen.txt", "later edit\n")
	if err := snapshot.CheckCurrent(ctx); err == nil {
		t.Fatal("stale proposal was accepted")
	}
	if string(snapshot.Files[0].After.Content) != "proposed\n" {
		t.Fatal("snapshot changed with working file")
	}
	diff, err := UnifiedDiff(ctx, snapshot.Files[0])
	if err != nil {
		t.Fatal(err)
	}
	if diff.Added != 1 || diff.Removed != 1 || diff.Binary {
		t.Fatalf("unexpected retained diff: %+v", diff)
	}
	if len(diff.Lines) != 3 || diff.Lines[2].Text != "proposed" || diff.Lines[2].NewLine == nil || *diff.Lines[2].NewLine != 1 {
		t.Fatalf("diff substituted live content or lost gutter identity: %+v", diff)
	}
	if git("diff", "--cached", "--binary") != staged {
		t.Fatal("capture changed unrelated staged work")
	}
	for _, paths := range [][]string{{"../outside.txt"}, {"chosen.txt", "chosen.txt"}, {".git/config"}} {
		if _, err := Capture(ctx, root, paths); err == nil {
			t.Fatalf("invalid manifest accepted: %v", paths)
		}
	}
	write("empty.txt", "")
	added, err := Capture(ctx, root, []string{"empty.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if added.Files[0].Before.Exists || !added.Files[0].After.Exists {
		t.Fatal("empty addition collapsed into missing file")
	}
}
