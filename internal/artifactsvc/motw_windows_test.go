//go:build windows

package artifactsvc

import (
	"context"
	"os"
	"strings"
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
