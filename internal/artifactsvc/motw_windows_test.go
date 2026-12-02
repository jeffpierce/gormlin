//go:build windows

package artifactsvc

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The real stream, not a stub: after open_external the copy carries a
// Zone.Identifier alternate data stream with ZoneId=3.
func TestOpenExternalWritesZoneIdentifierStream(t *testing.T) {
	s, logs, id, _ := motwService(t)
	r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if !r.OK {
		t.Fatalf("open: %+v", r)
	}
	got, err := os.ReadFile(r.Path + ":Zone.Identifier")
	if err != nil {
		t.Fatalf("copy has no Zone.Identifier stream: %v", err)
	}
	if !strings.Contains(string(got), "[ZoneTransfer]") || !strings.Contains(string(got), "ZoneId=3") {
		t.Fatalf("stream content %q", got)
	}
	if logs.countAttr(0, "artifact open_external", "motw", "written") != 1 {
		t.Fatal("receipt line does not say motw=written")
	}
	// A second open reuses the file and still leaves the mark in place.
	_ = os.Remove(r.Path + ":Zone.Identifier")
	if r2 := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id}); !r2.OK {
		t.Fatalf("second open: %+v", r2)
	}
	if _, err := os.ReadFile(r.Path + ":Zone.Identifier"); err != nil {
		t.Fatalf("reused copy was not re-marked: %v", err)
	}
}

// The failure the reviewer reproduced for real: another handle holds the stream
// open exclusively, so the write is refused. The open still launches, and every
// refusal is an ERROR carrying the OS cause, the path and the effect.
func TestOpenExternalWithStreamHeldExclusivelyLogsErrors(t *testing.T) {
	s, _, id, l := motwService(t)
	var text strings.Builder
	s.Log = slog.New(slog.NewTextHandler(&text, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	if !r.OK {
		t.Fatalf("first open: %+v", r)
	}
	name, err := syscall.UTF16PtrFromString(r.Path + ":Zone.Identifier")
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatalf("hold the stream: %v", err)
	}
	for i := 0; i < 2; i++ {
		if r := s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id}); !r.OK {
			t.Fatalf("open while held: %+v", r)
		}
	}
	_ = syscall.CloseHandle(h)
	s.OpenExternal(context.Background(), seam.ArtifactsOpenCommand{ID: id})
	t.Log("\n" + text.String())
	for _, want := range []string{"level=ERROR msg=\"artifact mark-of-the-web write failed\"", "consecutive_failures=2", "effect=\"opened without protected view\"", "Zone.Identifier", "motw=failed", "level=INFO msg=\"artifact mark-of-the-web write recovered\"", "failed_before=2"} {
		if !strings.Contains(text.String(), want) {
			t.Errorf("log lacks %s", want)
		}
	}
	if len(l.opened) != 4 {
		t.Errorf("launches %d, want 4", len(l.opened))
	}
}
