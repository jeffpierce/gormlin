package tools

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// A folder is proven when it is opened: a verdict taken before the folder was
// swapped for a link out does not open the link.
func TestOpenDirRefusesAFolderSwappedForALinkOut(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	project, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	sub := filepath.Join(project, "sub")
	for _, dir := range []string{sub, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})
	verdict := b.Check(sub)
	if !verdict.Allowed {
		t.Fatalf("folder inside refused: %+v", verdict)
	}
	if err := os.Rename(sub, sub+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sub); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dir, opened, err := b.OpenDir(verdict, sub)
	if dir != nil {
		dir.Close()
		t.Fatal("a folder swapped for a link out was opened for enumeration")
	}
	if err != nil || opened.Allowed || !strings.Contains(opened.Reason, "changed while it was being opened") {
		t.Fatalf("opened=%+v err=%v", opened, err)
	}
}

// When the platform can name an open file and fails to, the open is not
// proven and is refused; only a platform with no way to name it falls back.
func TestOpenFailsClosedWhenTheNativeProofErrors(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(project, "a.txt")
	if err := os.WriteFile(file, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})
	t.Cleanup(func() { finalPathOf = pathid.FinalPath })
	finalPathOf = func(*os.File) (string, error) { return "", errors.New("handle query failed") }
	if f, verdict, err := b.Open(file); f != nil || err != nil || verdict.Allowed || !strings.Contains(verdict.Cause, "could not name the opened file") {
		if f != nil {
			f.Close()
		}
		t.Fatalf("a failed native proof was not refused: verdict=%+v err=%v", verdict, err)
	}
	finalPathOf = func(*os.File) (string, error) { return "", pathid.ErrUnsupported }
	f, verdict, err := b.Open(file)
	if f == nil || err != nil {
		t.Fatalf("the fallback for a platform with no handle path refused: verdict=%+v err=%v", verdict, err)
	}
	f.Close()
}
