//go:build windows

package conversation

import (
	"bytes"
	"crypto/sha256"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"testing"
)

// A transcript another process holds without sharing is unreadable, not
// changed: the decline must say so and keep the sharing violation.
func TestArchiveDeclineKeepsUnreadableSourceCause(t *testing.T) {
	f, path, line := sidecarFixture(t)
	if err := os.WriteFile(path, line("valid"), 0600); err != nil {
		t.Fatal(err)
	}
	pin, _ := openSidecarTest(t, f, transcriptIndexStrict)
	if err := pin.Close(); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	held, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(held)

	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	prepareArchivedSidecar(path, path+gzSuffix, [sha256.Size]byte{})(false)
	got := logs.String()
	if !strings.Contains(got, "reason=source_unreadable") || !strings.Contains(got, "error=") {
		t.Fatalf("unreadable transcript decline lost its reason or error: %s", got)
	}
	if strings.Contains(got, "reason=source_changed") {
		t.Fatalf("an unreadable transcript was reported as changed: %s", got)
	}
}
