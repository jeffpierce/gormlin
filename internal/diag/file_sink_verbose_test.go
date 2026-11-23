package diag

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

// segmentsAfterRotating writes enough records to roll the active file many
// times and returns how many compressed segments remain once the sink closes.
func segmentsAfterRotating(t *testing.T, verbose bool) int {
	t.Helper()
	path := filepath.Join(t.TempDir(), "diag.jsonl")
	sink, err := NewFileSink(path, 128, 2)
	if err != nil {
		t.Fatal(err)
	}
	sink.SetVerbose(verbose)
	logger := slog.New(sink)
	for i := 0; i < 24; i++ {
		logger.Info("rotation", "index", i, "payload", strings.Repeat("x", 220))
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := InspectRetention(path, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
	if err != nil {
		t.Fatal(err)
	}
	return len(info.Segments)
}

// While verbose, rotation prunes down to the newest VerboseSegmentCap segments;
// otherwise the same writes keep every segment the budget allows.
func TestVerboseRetentionKeepsTwoRolledSegments(t *testing.T) {
	if got := segmentsAfterRotating(t, true); got != VerboseSegmentCap {
		t.Fatalf("verbose: %d rolled segments kept, want %d", got, VerboseSegmentCap)
	}
	if got := segmentsAfterRotating(t, false); got <= VerboseSegmentCap {
		t.Fatalf("not verbose: %d rolled segments kept, want more than %d", got, VerboseSegmentCap)
	}
}

// Verbose means a floor below WARN or any debug module on, and the observer
// hears each flip (and the current state when registered).
func TestVerboseStateFollowsLevelAndModules(t *testing.T) {
	h := New()
	var seen []bool
	h.OnVerboseChange(func(v bool) { seen = append(seen, v) })
	steps := []struct {
		name  string
		apply func()
		want  bool
	}{
		{"default warn", func() {}, false},
		{"info floor", func() { h.SetLevel(slog.LevelInfo) }, true},
		{"back to warn", func() { h.SetLevel(slog.LevelWarn) }, false},
		{"debug module on", func() { h.SetModules([]string{"palace"}) }, true},
		{"module list emptied", func() { h.SetModules(nil) }, false},
		{"error floor is not verbose", func() { h.SetLevel(slog.LevelError) }, false},
		{"trace floor", func() { h.SetLevel(LevelTrace) }, true},
	}
	for _, step := range steps {
		step.apply()
		if h.Verbose() != step.want {
			t.Fatalf("%s: Verbose = %v, want %v", step.name, h.Verbose(), step.want)
		}
	}
	want := []bool{false, true, false, true, false, true}
	if len(seen) != len(want) {
		t.Fatalf("observer saw %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("observer saw %v, want %v", seen, want)
		}
	}
	// A derived logger shares the same state.
	derived := h.WithAttrs([]slog.Attr{slog.String(AttrModule, "x")}).(*Handler)
	if derived.Verbose() != h.Verbose() {
		t.Fatal("derived handler disagrees about verbosity")
	}
}

// The slot hands its verbose state to a sink published by a later Swap.
func TestSlotSwapCarriesVerboseState(t *testing.T) {
	dir := t.TempDir()
	first, err := NewFileSink(filepath.Join(dir, "a.jsonl"), 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot := NewFileSinkSlot(first, "json", filepath.Join(dir, "a.jsonl"))
	defer slot.Close()
	slot.SetVerbose(true)
	if !first.verbose.Load() {
		t.Fatal("active sink did not receive the verbose state")
	}
	second, err := NewFileSink(filepath.Join(dir, "b.jsonl"), 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := slot.Swap(second, "json", filepath.Join(dir, "b.jsonl")); err != nil {
		t.Fatal(err)
	}
	if !second.verbose.Load() {
		t.Fatal("swapped-in sink did not inherit the verbose state")
	}
}
