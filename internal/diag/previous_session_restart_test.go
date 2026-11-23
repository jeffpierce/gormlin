package diag

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A restart quit that logs no shutdown receipt did not finish ending: the
// session is not clean (it hung in shutdown or was killed), and the scan says a
// restart was requested. A declined request is neither.
func TestScanPreviousSessionsRecordsRestartRequestedQuit(t *testing.T) {
	line := func(sec int, msg string) string {
		return `{"time":"` + time.Date(2026, 11, 22, 12, 0, sec, 0, time.UTC).Format(time.RFC3339) + `","msg":"` + msg + `","session_id":"old"}`
	}
	scan := func(msgs ...string) PreviousSession {
		t.Helper()
		var lines []string
		for i, m := range msgs {
			lines = append(lines, line(i, m))
		}
		path := filepath.Join(t.TempDir(), "gormlin.log.jsonl")
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := ScanPreviousSessions(path, 0, time.Time{}, "current")
		if err != nil || got.Newest == nil {
			t.Fatalf("scan: %+v %v", got, err)
		}
		return *got.Newest
	}
	if s := scan("boot", "app.restart.requested", "goal continuation boundary observed"); s.CleanExit || s.EndedBy != "" || !s.RestartRequested {
		t.Fatalf("restart quit without a shutdown receipt: clean=%v ended_by=%q restart_requested=%v", s.CleanExit, s.EndedBy, s.RestartRequested)
	}
	if s := scan("boot", "app.restart.requested", "app.restart.declined", "later work"); s.CleanExit || s.EndedBy != "" {
		t.Fatalf("declined restart still counted as an ending: clean=%v ended_by=%q", s.CleanExit, s.EndedBy)
	}
}
