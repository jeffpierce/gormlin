package review

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// A repository named by its 8.3 spelling is captured under its long name, so
// a file inside it, large or in a folder, is not taken for one outside.
func TestCaptureAcceptsWindowsShortRepositoryPath(t *testing.T) {
	f := newWorktreeFixture(t)
	long, err := filepath.EvalSymlinks(f.worktree.Path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := windows.UTF16PtrFromString(long)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		t.Fatalf("short spelling of %s: length=%d, err=%v", long, n, err)
	}
	short := windows.UTF16ToString(buf[:n])
	if strings.EqualFold(short, long) {
		t.Skip("no 8.3 spelling on this volume")
	}
	if err := os.Mkdir(filepath.Join(long, "folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(long, "folder/large.bin", strings.Repeat("a", MaxFileBytes+1))
	snapshot, err := Capture(f.ctx, short, []string{"folder/large.bin"})
	if err != nil {
		t.Fatalf("capture through %s: %v", short, err)
	}
	if snapshot.Repository != long || len(snapshot.Files) != 1 || snapshot.Files[0].After.Size != MaxFileBytes+1 {
		t.Fatalf("captured %s, want %s with one large file", snapshot.Repository, long)
	}
}
