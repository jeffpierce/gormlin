package introspect

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func logTestRecord(stamp, msg string) string {
	return `{"time":"` + stamp + `","msg":"` + msg + `"}`
}

func gzipLogTestRecords(t *testing.T, records ...string) []byte {
	t.Helper()
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	for _, record := range records {
		if _, err := writer.Write([]byte(record + "\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes()
}

// fixture: three hourly segments (named by rotation instants) and an active file.
func logSearchFixture(t *testing.T) (diag.RetentionInfo, []logFile, time.Time) {
	t.Helper()
	dir := t.TempDir()
	active := filepath.Join(dir, "gormlin.log.jsonl")
	base := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	info := diag.RetentionInfo{Directory: dir, ActivePath: active}
	for hour := 0; hour < 3; hour++ {
		start, end := base.Add(time.Duration(hour)*time.Hour), base.Add(time.Duration(hour+1)*time.Hour)
		path := fmt.Sprintf("%s.segment-%d-%d.gz", active, start.UnixNano(), end.UnixNano())
		stamp := func(m int) string { return start.Add(time.Duration(m) * time.Minute).Format(time.RFC3339) }
		data := gzipLogTestRecords(t, logTestRecord(stamp(1), fmt.Sprintf("hit h%d first", hour)), logTestRecord(stamp(2), "noise"), logTestRecord(stamp(3), fmt.Sprintf("hit h%d second", hour)))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		info.Segments = append(info.Segments, diag.LogSegment{Path: path, Compressed: true})
	}
	activeLine := logTestRecord(base.Add(3*time.Hour+time.Minute).Format(time.RFC3339), "hit active")
	if err := os.WriteFile(active, []byte(activeLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	files, err := logFiles(info)
	if err != nil {
		t.Fatal(err)
	}
	return info, files, base
}

func TestSearchStopsAtLimitNewestFirst(t *testing.T) {
	_, files, _ := logSearchFixture(t)
	lines, stats, err := scanLogs(context.Background(), files, 3, regexp.MustCompile("hit"), logWindow{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// active (1 hit) then the newest segment (2 hits, newest first); the two older segments are never opened.
	if len(lines) != 3 || !strings.Contains(lines[0], "hit active") || !strings.Contains(lines[1], "h2 second") || !strings.Contains(lines[2], "h2 first") {
		t.Fatalf("lines=%q", lines)
	}
	if stats.opened != 2 || stats.stoppedBy != stoppedByLimit || stats.bytes == 0 {
		t.Fatalf("stats=%+v, want 2 files opened, stopped by limit, bytes counted", stats)
	}
}

func TestSearchWindowSkipsSegmentsByName(t *testing.T) {
	_, files, base := logSearchFixture(t)
	check := func(since, until time.Time, wantOpened, wantSkipped int, wantFirst string) {
		t.Helper()
		window := logWindow{since: since, until: until, enabled: true}
		lines, stats, err := scanLogs(context.Background(), files, 50, regexp.MustCompile("hit"), window, nil)
		if err != nil {
			t.Fatal(err)
		}
		if stats.opened != wantOpened || stats.skipped != wantSkipped || stats.stoppedBy != "" {
			t.Fatalf("since=%v until=%v stats=%+v, want opened=%d skipped=%d", since, until, stats, wantOpened, wantSkipped)
		}
		if wantFirst != "" && (len(lines) == 0 || !strings.Contains(lines[0], wantFirst)) {
			t.Fatalf("lines=%q, want first %q", lines, wantFirst)
		}
	}
	// since inside hour 2: the two older segments (rotated before since) are skipped.
	check(base.Add(2*time.Hour+2*time.Minute), time.Time{}, 2, 2, "hit active")
	// until inside hour 0: segments 1 and 2 start after until, and the active file is read since it has no range.
	check(time.Time{}, base.Add(30*time.Minute), 2, 2, "h0 second")
	// until before everything: the oldest retained segment has no older neighbour to bound it, so it is read; the rest are skipped.
	check(base.Add(-48*time.Hour), base.Add(-47*time.Hour), 2, 2, "")
}

func TestSearchCancelReturnsPartialWithCause(t *testing.T) {
	_, files, _ := logSearchFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	lines, stats, err := scanLogs(ctx, files, 50, regexp.MustCompile("hit"), logWindow{}, nil)
	if err != nil || len(lines) != 0 || stats.stoppedBy != stoppedByCancel || stats.opened != 0 {
		t.Fatalf("lines=%q stats=%+v err=%v, want nothing read and stopped_by cancel", lines, stats, err)
	}
	ctx, cancelLate := context.WithCancel(context.Background())
	defer cancelLate()
	progress := func(processed, _ int, _ scanStats) {
		if processed == 1 {
			cancelLate()
		}
	}
	lines, stats, err = scanLogs(ctx, files, 50, regexp.MustCompile("hit"), logWindow{}, progress)
	if err != nil || stats.stoppedBy != stoppedByCancel || stats.opened != 1 || len(lines) != 1 {
		t.Fatalf("lines=%q stats=%+v err=%v, want the first file's hit then stopped_by cancel", lines, stats, err)
	}
	dead, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	if _, stats, _ := scanLogs(dead, files, 5, nil, logWindow{}, nil); stats.stoppedBy != stoppedByDeadline {
		t.Fatalf("stoppedBy=%q, want deadline", stats.stoppedBy)
	}
}

func TestSearchAndTailPayloadsCarryCoverageAndRedaction(t *testing.T) {
	info, _, _ := logSearchFixture(t)
	secret := logTestRecord("2026-11-24T03:30:00Z", `Authorization: Bearer sk-ant-abcdefghijklmnopqrstuvwxyz0123456789`)
	f, err := os.OpenFile(info.ActivePath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(secret + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	source := func(context.Context) (diag.RetentionInfo, error) { return info, nil }
	run := func(req familyRequest) map[string]any {
		t.Helper()
		result, err := runLogs(context.Background(), req, source)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(result.Content), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	search := run(familyRequest{Mode: "search", Filter: "authorization", Limit: "1"})
	coverage, _ := search["coverage"].(map[string]any)
	if coverage == nil || coverage["complete"] != false || coverage["stopped_by"] != "limit" || coverage["segments_total"] != float64(4) || coverage["bytes_read"] == nil {
		t.Fatalf("coverage=%v", coverage)
	}
	if body, _ := json.Marshal(search["lines"]); bytes.Contains(body, []byte("abcdefghijklmnopqrstuvwxyz")) {
		t.Fatalf("secret leaked in search lines: %s", body)
	}
	tail := run(familyRequest{Mode: "tail", Limit: "2"})
	tailLines := tail["lines"].([]any)
	if len(tailLines) != 2 || strings.Contains(tailLines[1].(string), "sk-ant") {
		t.Fatalf("tail lines=%v", tailLines)
	}
	if tail["coverage"].(map[string]any)["stopped_by"] != "limit" {
		t.Fatalf("tail coverage=%v", tail["coverage"])
	}
}

func TestFoldLiteralMatchesLikeRegexp(t *testing.T) {
	lines := []string{"", "abc", "xxABCxx", "aBc", "ab", "xaxbxc", "op-123_AbC end", "zzzzzzzzzzzzzzzzzzzzzzzzzzz", "tail Z", "A", "aaab", "AAAB"}
	for _, filter := range []string{"abc", "ABC", "a", "z", "aab", "op-123_abc", "tail z", " ", "x"} {
		matcher, err := compileLogFilter(filter)
		if _, literal := matcher.(foldLiteral); !literal || err != nil {
			t.Fatalf("filter %q should use the literal matcher (err %v)", filter, err)
		}
		want := regexp.MustCompile("(?i)" + filter)
		for _, line := range lines {
			if got := matcher.Match([]byte(line)); got != want.MatchString(line) {
				t.Fatalf("filter %q line %q: literal=%v regexp=%v", filter, line, got, want.MatchString(line))
			}
		}
	}
	guarded := regexp.MustCompile("(?i)diag.log.[a-z]+d")
	if matcher, _ := compileLogFilter("diag.log.[a-z]+d"); matcher == nil || func() bool { _, ok := matcher.(guardedRegexp); return !ok }() {
		t.Fatal("a regexp with a required literal should be guarded by it")
	} else {
		for _, line := range []string{"x DIAG.LOG.rotated y", "diag.log.", "diagxlogxpruned", "nothing", "diag.log.d"} {
			if got := matcher.Match([]byte(line)); got != guarded.MatchString(line) {
				t.Fatalf("guarded line %q: got %v want %v", line, got, guarded.MatchString(line))
			}
		}
	}
	for _, filter := range []string{"a.c", "a|b", "caf\u00e9", "[0-9]+", "ab(c|d)"} {
		if matcher, err := compileLogFilter(filter); err != nil {
			t.Fatal(err)
		} else if _, literal := matcher.(foldLiteral); literal {
			t.Fatalf("filter %q must stay on the regexp engine", filter)
		}
	}
}
