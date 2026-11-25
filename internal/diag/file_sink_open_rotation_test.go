package diag

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file the previous session left past maxBytes is rotated at open. Its segment
// starts where the newest earlier segment ended, not at the file's modification
// time (the previous session's last write), and the receipt says why.
func TestOversizedFileAtOpenRotatesWithItsRealStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diag.jsonl")
	first, err := NewFileSink(path, 128, 2)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(first)
	for i := 0; i < 6; i++ {
		logger.Info("before", "payload", strings.Repeat("x", 220))
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := InspectRetention(path, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
	if err != nil || len(before.Segments) == 0 {
		t.Fatalf("setup: %d segments, err %v", len(before.Segments), err)
	}
	newestEnd := before.Segments[0].End
	for _, segment := range before.Segments {
		if segment.End.After(newestEnd) {
			newestEnd = segment.End
		}
	}
	if err := os.WriteFile(path, []byte(strings.Repeat("y", 5000)), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := NewFileSink(path, 4000, 2)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := InspectRetention(path, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
	if err != nil {
		t.Fatal(err)
	}
	var carried *LogSegment
	for i, segment := range after.Segments {
		if segment.UncompressedBytes == 5000 {
			carried = &after.Segments[i]
		}
	}
	if carried == nil {
		t.Fatalf("no segment holds the 5000 bytes left by the previous session: %+v", after.Segments)
	}
	if !carried.Start.Equal(newestEnd) {
		t.Fatalf("segment starts %s, want the previous segment's end %s", carried.Start, newestEnd)
	}
	active, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(active), "oversized_at_open") {
		t.Fatalf("receipt does not name oversized_at_open: %s", active)
	}
}
