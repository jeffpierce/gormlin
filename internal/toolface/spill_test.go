// ported from gormlin-app internal/mcp/server/spill_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: constructor call shape only.
// divergences: none.
package toolface

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSpill_OverBudgetResultLandsOnDisk: the full result survives in the spill
// file (pretty-printed, being JSON) and the truncation note carries the path.
func TestSpill_OverBudgetResultLandsOnDisk(t *testing.T) {
	dir := t.TempDir()
	s := New(Options{Name: "gormlin-palace", MaxResultChars: 100, SpillDir: dir})

	full := `{"results":["` + strings.Repeat("x", 300) + `"]}`
	got := s.clampText("palace_memory", full)

	if !strings.Contains(got, "COMPLETE result") || !strings.Contains(got, dir) {
		t.Fatalf("truncation note does not point at the spill file: %q", got[len(got)-250:])
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 spill file, got %d (err %v)", len(entries), err)
	}
	if !strings.HasPrefix(entries[0].Name(), "palace_memory-") {
		t.Errorf("spill file not named after the tool: %s", entries[0].Name())
	}

	data, err := os.ReadFile(filepath.Join(dir, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\n") {
		t.Error("valid JSON was not pretty-printed for line-based paging")
	}
	var fromFile, original any
	if err := json.Unmarshal(data, &fromFile); err != nil {
		t.Fatalf("spill file is not valid JSON: %v", err)
	}
	if err := json.Unmarshal([]byte(full), &original); err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(fromFile)
	b, _ := json.Marshal(original)
	if string(a) != string(b) {
		t.Error("spill file content differs from the original result")
	}
}

// TestSpill_DisabledAndUnderBudget: no SpillDir means an advice-only note; under
// budget means no file regardless.
func TestSpill_DisabledAndUnderBudget(t *testing.T) {
	s := New(Options{Name: "gp", MaxResultChars: 50})
	got := s.clampText("t", strings.Repeat("a", 200))
	if !strings.Contains(got, "Narrow the query") || strings.Contains(got, "COMPLETE result") {
		t.Errorf("spill-less truncation note wrong: %q", got)
	}

	dir := t.TempDir()
	s = New(Options{Name: "gp", MaxResultChars: 1000, SpillDir: dir})
	if got := s.clampText("t", "small"); got != "small" {
		t.Errorf("under-budget text modified: %q", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("under-budget call wrote a spill file")
	}
}

// TestSpill_SweepRemovesOldFiles: a stale scratch file disappears on the next
// spill; the fresh one stays.
func TestSpill_SweepRemovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "old-tool-20200101-000000.000000000.txt")
	if err := os.WriteFile(stale, []byte("ancient"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	s := New(Options{Name: "gp", MaxResultChars: 10, SpillDir: dir})
	s.clampText("fresh_tool", strings.Repeat("b", 100))

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(entries) != 1 || !strings.HasPrefix(names[0], "fresh_tool-") {
		t.Errorf("sweep left wrong files: %v", names)
	}
}
