package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The handle opened is confirmed against the boundary: a file swapped for a
// link after the check is refused at the open, not read.
func TestOpenConfirmsTheHandleIsWhereTheCheckLooked(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	key := filepath.Join(home, ".ssh", "id_test")
	for path, content := range map[string]string{
		filepath.Join(project, "notes.txt"): "inside\n", filepath.Join(outside, "o.txt"): "OUTSIDE\n", key: "KEY\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ target, wants string }{
		{filepath.Join(outside, "o.txt"), "changed while it was being opened"},
		{key, "is inside one (SSH keys)"},
	} {
		b := NewReadBoundary([]string{project}, nil, CredentialSources{})
		name := filepath.Join(project, "notes.txt")
		checked := b.Check(name)
		if !checked.Allowed {
			t.Fatalf("plain file refused: %+v", checked)
		}
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(c.target, name); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlinks need a privilege here: %v", err)
			}
			t.Fatal(err)
		}
		file, verdict, err := b.OpenVerdict(checked, name)
		if file != nil {
			file.Close()
			t.Fatalf("a file swapped for a link to %s was opened", c.target)
		}
		if err != nil || verdict.Allowed || !strings.Contains(verdict.Reason, c.wants) {
			t.Fatalf("swap to %s: verdict=%+v err=%v", c.target, verdict, err)
		}
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte("inside\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Containment is by file identity: a project folder named in another case is
// the same folder where the volume ignores case. Skipped where it does not.
func TestReadBoundaryFolderInAnotherCaseIsTheSameFolder(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "Project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "PROJECT")
	if _, err := os.Stat(other); err != nil {
		t.Skip("this volume tells cases apart")
	}
	if err := os.WriteFile(filepath.Join(project, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := NewReadBoundary([]string{other}, nil, CredentialSources{})
	if verdict := b.Check(filepath.Join(base, "project", "a.txt")); !verdict.Allowed {
		t.Fatalf("same folder in another case refused: %+v", verdict)
	}
}
