package review

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// personalGit makes config, and attributes when given, the person's own git
// settings for the test.
func personalGit(t *testing.T, config, attributes string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if attributes != "" {
		config += "[core]\n\tattributesFile = \"" + filepath.ToSlash(write("attributes", attributes)) + "\"\n"
	}
	t.Setenv("GIT_CONFIG_GLOBAL", write("gitconfig", config))
}

// The person's git settings neither hide a changed file nor refuse one that
// rightly has no rows.
func TestUnifiedDiffsUnderPersonalGitSettings(t *testing.T) {
	for _, c := range []struct{ name, config, attributes string }{
		{name: "defaults"},
		{name: "noprefix", config: "[diff]\n\tnoprefix = true\n"},
		{name: "mnemonicPrefix", config: "[diff]\n\tmnemonicPrefix = true\n"},
		{name: "attributes without diff", attributes: "* -diff\n"},
		{name: "autocrlf", config: "[core]\n\tautocrlf = true\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			personalGit(t, c.config, c.attributes)
			mode := fileChange("mode.sh", "same\n", "same\n")
			mode.After.Mode = "100755"
			files := []FileChange{
				fileChange("first.txt", "one\n", "two\n"),
				{Path: "added-empty.txt", After: fileImage("")},
				mode,
				fileChange("picture.bin", "a\x00b", "a\x00c"),
				{Path: "large.txt", Before: fileImage("small\n"), After: FileImage{Exists: true, Mode: "100644", SHA256: "unread", Size: MaxFileBytes + 1}},
				{Path: "added.txt", After: fileImage("new\n")},
				{Path: "deleted.txt", Before: fileImage("old\n")},
				fileChange("endings.txt", "a\r\nb\r\n", "a\nb\n"),
				fileChange("last.txt", "three\n", "four\n"),
			}
			if err := unifiedDiffs(context.Background(), files); err != nil {
				t.Fatal(err)
			}
			for i, want := range []struct {
				added, removed, lines int
				binary, large         bool
			}{
				{added: 1, removed: 1, lines: 3},
				{},
				{},
				{binary: true},
				{large: true},
				{added: 1, lines: 2},
				{removed: 1, lines: 2},
				{added: 2, removed: 2, lines: 5},
				{added: 1, removed: 1, lines: 3},
			} {
				if files[i].Path == "endings.txt" && c.name == "autocrlf" {
					want.added, want.removed, want.lines = 0, 0, 0 // git compares CRLF as LF
				}
				got := files[i].Diff
				if got.Path != files[i].Path || got.Added != want.added || got.Removed != want.removed || len(got.Lines) != want.lines || got.Binary != want.binary || got.TooLarge != want.large {
					t.Errorf("%s: %+v, want %+v", files[i].Path, got, want)
				}
			}
		})
	}
}

// When git leaves a changed text file out of its answer, as it does here for
// text it treats as a keyword expansion, the change is refused by name and not
// shown as an empty diff.
func TestUnifiedDiffsRefusesAMissingFile(t *testing.T) {
	personalGit(t, "", "* ident\n")
	files := []FileChange{
		fileChange("shown.txt", "one\n", "two\n"),
		fileChange("missing.txt", "$Id: one $\n", "$Id: two $\n"),
	}
	err := unifiedDiffs(context.Background(), files)
	if err == nil || !strings.Contains(err.Error(), `git returned no diff for changed file "missing.txt"`) {
		t.Fatalf("want the missing file named, got %v", err)
	}
}
