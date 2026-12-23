package tools

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

// openAs opens path as an fs read that a rule can decide, with named answering
// what the system calls the open file.
func openAs(t *testing.T, path string, look func(*CallPlace), named func(*os.File) (string, error)) string {
	t.Helper()
	call := &walkCall{action: "read", paths: func() []string { return []string{path} },
		evaluateBy: func(func(string, string) bool, []toolperm.HeldPath, []string, ...string) toolperm.Verdict {
			return toolperm.Verdict{Outcome: toolperm.Allow}
		}}
	ctx := context.WithValue(context.Background(), walkCallKey{}, call)
	decidePlaces(ctx, "fs", "read", nil, Resource{Kind: "path", Primary: path}, nil)
	look(call.places[0])
	t.Cleanup(func() { finalPathOf = pathid.FinalPath })
	finalPathOf = named
	file, _, err := OpenDecided(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if file == nil {
		return ""
	}
	defer file.Close()
	body, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func placeTree(t *testing.T) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"in/y.txt": "decided", "shut/y.txt": "HIDDEN"} {
		path := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return base
}

// The path can lead elsewhere for the open alone, and back before anything is
// compared. What the open file is counts, not what the path leads to then.
func TestOpenDecidedIsNotFooledByASwapThatIsUndone(t *testing.T) {
	base := placeTree(t)
	in, aside := filepath.Join(base, "in"), filepath.Join(base, "aside")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	got := openAs(t, filepath.Join(in, "y.txt"), func(*CallPlace) {
		must(os.Rename(in, aside))
		if runtime.GOOS == "windows" {
			must(exec.Command("cmd", "/c", "mklink", "/J", in, filepath.Join(base, "shut")).Run())
		} else {
			must(os.Symlink(filepath.Join(base, "shut"), in))
		}
	}, func(file *os.File) (string, error) {
		must(os.Remove(in))
		must(os.Rename(aside, in))
		return pathid.FinalPath(file)
	})
	if got != "" {
		t.Errorf("read %q", got)
	}
}

// A file system that cannot name an open file: the identity decides alone.
func TestOpenDecidedWhereTheSystemNamesNoFile(t *testing.T) {
	base := placeTree(t)
	unnamed := func(*os.File) (string, error) { return "", pathid.ErrUnsupported }
	forget := func(p *CallPlace) { p.named = false }
	path := filepath.Join(base, "in", "y.txt")
	if got := openAs(t, path, forget, unnamed); got != "decided" {
		t.Errorf("read %q", got)
	}
	if got := openAs(t, path, func(p *CallPlace) {
		forget(p)
		if err := os.Rename(filepath.Join(base, "shut", "y.txt"), path); err != nil {
			t.Fatal(err)
		}
	}, unnamed); got != "" {
		t.Errorf("another file was read: %q", got)
	}
	if got := openAs(t, path, func(*CallPlace) {}, unnamed); got != "" {
		t.Errorf("a file the system named before and not now was read: %q", got)
	}
}
