package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Between file systems a move copies, and a copy would follow a link. The tool
// copies no folder that way, and a link given itself is decided by where it
// leads, so nothing behind a link in a denied folder is ever copied.
func TestMoveAcrossFileSystemsCopiesNothingDenied(t *testing.T) {
	f := newDecidedFixture(t)
	there, err := os.MkdirTemp("/dev/shm", "gormlin-inside-*")
	if err != nil {
		t.Skipf("no second file system: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(there) })
	var here, shm syscall.Stat_t
	if err := syscall.Stat(f.project, &here); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Stat(there, &shm); err != nil {
		t.Fatal(err)
	}
	if here.Dev == shm.Dev {
		t.Skip("/dev/shm is on the same file system")
	}
	f.tier = seam.PermissionTierFull
	if err := os.Symlink(f.at("other/x.txt"), f.at("a/link.txt")); err != nil {
		t.Fatal(err)
	}
	f.rule("fs", f.at("other"), seam.PermissionDeny)
	before := contentsOf(t, f.project)
	for source, says := range map[string]string{"a": "copy requires a regular source file", "a/link.txt": "leads to a place the operator's permission rules do not allow"} {
		result := f.call("fs", map[string]any{"action": "move", "source": source, "destination": filepath.Join(there, "moved")})
		if !result.IsError || !strings.Contains(result.Content, says) {
			t.Errorf("%s: %s", source, result.Content)
		}
	}
	if left, _ := os.ReadDir(there); len(left) != 0 || contentsOf(t, f.project) != before {
		t.Errorf("something moved: %v", left)
	}
}
