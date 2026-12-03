package palace

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func journalLine(t *testing.T, level slog.Level, frame journalFrame) string {
	t.Helper()
	var buf bytes.Buffer
	s := &Store{dir: t.TempDir(), log: slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level}))}
	s.journalDiagnostic("graph", "main", frame, 10, "ok", "")
	return buf.String()
}

func TestJournalAppendLineIsDebug(t *testing.T) {
	frame := journalFrame{Sequence: 3}
	if got := journalLine(t, slog.LevelInfo, frame); got != "" {
		t.Fatalf("append line leaked at INFO: %s", got)
	}
	got := journalLine(t, slog.LevelDebug, frame)
	for _, want := range []string{"level=DEBUG", "msg=\"palace journal\"", "sequence=3", "bytes_written=10"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
	var buf bytes.Buffer
	s := &Store{dir: t.TempDir(), log: slog.New(slog.NewTextHandler(&buf, nil))}
	s.journalDiagnostic("graph", "main", frame, 0, "failed", "boom")
	if !strings.Contains(buf.String(), "level=ERROR") {
		t.Fatalf("failure line changed level: %s", buf.String())
	}
}

func targetCount(t *testing.T, d *stateDelta) any {
	t.Helper()
	out := stateDeltaSummary(d)
	for i := 0; i+1 < len(out); i += 2 {
		if out[i] == "index_targets_changed" {
			return out[i+1]
		}
	}
	t.Fatal("no index_targets_changed")
	return nil
}

func TestStateDeltaSummaryCountsRunTargets(t *testing.T) {
	first := &stateDelta{Runs: []indexRunDelta{{RunID: "r", Whole: true, Run: indexRun{Targets: map[int64]indexTarget{1: {}, 2: {}, 3: {}}}}}}
	if got := targetCount(t, first); got != 3 {
		t.Fatalf("first frame: %v, want 3", got)
	}
	step := &stateDelta{Runs: []indexRunDelta{{RunID: "r", Targets: map[int64]indexTarget{2: {}}, TargetsRemoved: []int64{3}}}}
	if got := targetCount(t, step); got != 2 {
		t.Fatalf("step frame: %v, want 2", got)
	}
	one := &stateDelta{Runs: []indexRunDelta{{RunID: "r", Targets: map[int64]indexTarget{7: {}}}}}
	if got := targetCount(t, one); got != 1 {
		t.Fatalf("reconcile frame: %v, want 1", got)
	}
}
