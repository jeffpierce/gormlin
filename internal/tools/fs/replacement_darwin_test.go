package fs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// An edit keeps the destination's xattrs, ACL, mode and user flags, using no
// subprocess (the old /bin/cp -p child is what hung on 2026-12-08).
func TestStagedWriteKeepsDarwinMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(path, "user.gormlin", []byte("kept"), 0); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
		t.Fatalf("chmod +a: %v %s", err, out)
	}
	if err := unix.Chflags(path, unix.UF_HIDDEN); err != nil {
		t.Fatal(err)
	}
	hasACL := func() bool {
		out, _ := exec.Command("/bin/ls", "-le", path).Output()
		return strings.Contains(string(out), "everyone allow read")
	}
	if !hasACL() {
		t.Fatal("test setup: ACL not applied")
	}
	before, err := snapshotFile(byName(path))
	if err != nil {
		t.Fatal(err)
	}
	folder, name := byName(path)
	if _, err := stagedWrite(context.Background(), folder, name, []byte("new"), true, before); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "new" {
		t.Fatalf("content %q", data)
	}
	buf := make([]byte, 16)
	if n, err := unix.Getxattr(path, "user.gormlin", buf); err != nil || string(buf[:n]) != "kept" {
		t.Fatalf("xattr %q %v", buf[:n], err)
	}
	if !hasACL() {
		t.Fatal("ACL lost")
	}
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil || st.Mode&0o777 != 0o640 || st.Flags&unix.UF_HIDDEN == 0 {
		t.Fatalf("mode %o flags %#x err %v", st.Mode&0o777, st.Flags, err)
	}
}

// Try, don't check: no flag precheck. The rename itself refuses an immutable
// destination, which is left unchanged with no stage behind.
func TestStagedWriteRefusesImmutableDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unix.Chflags(path, unix.UF_IMMUTABLE); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Chflags(path, 0) })
	before, err := snapshotFile(byName(path))
	if err != nil {
		t.Fatal(err)
	}
	folder, name := byName(path)
	if _, err := stagedWrite(context.Background(), folder, name, []byte("new"), true, before); err == nil {
		t.Fatal("immutable destination replaced")
	}
	if data, _ := os.ReadFile(path); string(data) != "old" {
		t.Fatalf("content %q", data)
	}
	if stages, _ := filepath.Glob(filepath.Join(dir, ".gormlin-fs-*")); len(stages) != 0 {
		t.Fatalf("stage left behind: %v", stages)
	}
}

// A source swapped for a FIFO must not block open(2), as cp -p did.
func TestPreserveMetadataDoesNotBlockOnFIFO(t *testing.T) {
	dir := t.TempDir()
	fifo, stage := filepath.Join(dir, "fifo"), filepath.Join(dir, "stage")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- preserveMetadata(fifo, stage, nil) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("preserveMetadata blocked on a FIFO source")
	}
}
