package fs

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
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
