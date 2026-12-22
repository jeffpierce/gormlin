package fs

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// A Project-mode move between file systems still copies and then removes the
// source, with and without a file in the way.
func TestProjectMoveAcrossFileSystems(t *testing.T) {
	here := t.TempDir()
	there, err := os.MkdirTemp("/dev/shm", "gormlin-move-*")
	if err != nil {
		t.Skipf("no second file system: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(there) })
	device := func(path string) uint64 {
		var stat syscall.Stat_t
		if err := syscall.Stat(path, &stat); err != nil {
			t.Fatal(err)
		}
		return uint64(stat.Dev)
	}
	if device(here) == device(there) {
		t.Skip("/dev/shm is on the same file system")
	}
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{here, there}, nil, tools.CredentialSources{}))
	for _, overwrite := range []bool{false, true} {
		source, destination := filepath.Join(here, "a.txt"), filepath.Join(there, "b.txt")
		if err := os.WriteFile(source, []byte("moved"), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := Move(ctx, map[string]any{"source": source, "destination": destination, "overwrite": overwrite})
		if err != nil || result.IsError {
			t.Fatalf("overwrite=%t: %+v %v", overwrite, result, err)
		}
		if data, err := os.ReadFile(destination); err != nil || string(data) != "moved" {
			t.Fatalf("destination: %q %v", data, err)
		}
		if left, _ := os.ReadDir(here); len(left) != 0 {
			t.Fatalf("left in the source folder: %v", left)
		}
	}
}

// The source's folder is swapped for a link out of the project once the copy
// is in place: the source that was copied is retired in the folder that was
// checked, and the outside file of its name is not even renamed for a moment.
func TestProjectMoveAcrossFileSystemsRetiresTheCheckedSource(t *testing.T) {
	there, err := os.MkdirTemp("/dev/shm", "gormlin-move-*")
	if err != nil {
		t.Skipf("no second file system: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(there) })
	s, _ := newFolderSwap(t, "from")
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{s.project, there}, nil, tools.CredentialSources{}))
	copied := false
	testHookMutation = func(step string) {
		if step == "copied" {
			copied = true
			s.toggle()
		}
	}
	t.Cleanup(func() { testHookMutation = nil })
	destination := filepath.Join(there, "b.txt")
	_, err = Move(workspace.WithRoot(ctx, workspace.Root{Path: s.project}), map[string]any{"source": filepath.Join(s.project, "from", "a.txt"), "destination": destination})
	if !copied {
		t.Skip("/dev/shm is on the same file system")
	}
	if err != nil {
		t.Fatal(err)
	}
	s.requireUntouched("afterwards")
	if data, err := os.ReadFile(destination); err != nil || string(data) != "inside a" {
		t.Fatalf("destination: %q %v", data, err)
	}
	if left, _ := os.ReadDir(filepath.Join(s.project, "from-aside")); len(left) != 0 {
		t.Fatalf("left in the source folder: %v", left)
	}
}
