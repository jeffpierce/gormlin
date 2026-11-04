package diag

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestTransition(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	tr := NewTransition(2)
	lines := func() []string {
		out := strings.Split(strings.TrimSpace(buf.String()), "\n")
		buf.Reset()
		return out
	}
	has := func(line string, parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(line, p) {
				t.Fatalf("line %q lacks %q", line, p)
			}
		}
	}

	tr.Fail(log, slog.LevelError, "a", "disk", "save failed", "cause", "disk")
	tr.Fail(log, slog.LevelError, "a", "disk", "save failed", "cause", "disk")
	tr.Fail(log, slog.LevelError, "a", "disk", "save failed", "cause", "disk")
	l := lines()
	has(l[0], "level=ERROR", "cause=disk")
	has(l[1], "level=DEBUG", "repeat=1")
	has(l[2], "level=DEBUG", "repeat=2")

	tr.Fail(log, slog.LevelError, "a", "perm", "save failed", "cause", "perm")
	has(lines()[0], "level=ERROR", "cause=perm", "prior_cause=disk")

	if !tr.Recover(log, "a", "save recovered") {
		t.Fatal("recover of a failing key returned false")
	}
	has(lines()[0], "level=INFO", "recovered=true", "repeats=0", "prior_cause=perm")
	if tr.Recover(log, "a", "save recovered") || buf.Len() != 0 {
		t.Fatal("recover of a healthy key logged")
	}

	tr.Fail(log, slog.LevelWarn, "k1", "", "m")
	tr.Fail(log, slog.LevelWarn, "k2", "", "m")
	tr.Fail(log, slog.LevelWarn, "k3", "", "m")
	l = lines()
	if len(l) != 4 {
		t.Fatalf("want bound notice plus untracked failure, got %q", l)
	}
	has(l[2], "diag.transition_bound_reached", "bound=2", "level=WARN")
	has(l[3], "msg=m", "level=WARN")
	tr.Fail(log, slog.LevelWarn, "k3", "", "m")
	if l = lines(); len(l) != 1 || strings.Contains(l[0], "bound_reached") {
		t.Fatalf("bound notice repeated: %q", l)
	}
	tr.Recover(log, "k1", "ok")
	lines()
	tr.Fail(log, slog.LevelWarn, "k3", "", "m")
	has(lines()[0], "level=WARN")
	tr.Fail(log, slog.LevelWarn, "k3", "", "m")
	has(lines()[0], "level=DEBUG", "repeat=1")

	// Recovery reports the repeats of the episode it ends.
	tr.Recover(log, "k3", "ok")
	lines()
	tr.Fail(log, slog.LevelWarn, "r", "", "m")
	tr.Fail(log, slog.LevelWarn, "r", "", "m")
	tr.Fail(log, slog.LevelWarn, "r", "", "m")
	lines()
	tr.Recover(log, "r", "ok")
	has(lines()[0], "recovered=true", "repeats=2")

	// A freed slot re-arms the bound notice.
	tr.Recover(log, "k2", "ok")
	lines()
	tr.Fail(log, slog.LevelWarn, "x", "", "m")
	tr.Fail(log, slog.LevelWarn, "y", "", "m")
	tr.Fail(log, slog.LevelWarn, "z", "", "m")
	if l = lines(); len(l) != 4 || !strings.Contains(l[2], "bound_reached") {
		t.Fatalf("bound notice did not re-arm: %q", l)
	}
}
