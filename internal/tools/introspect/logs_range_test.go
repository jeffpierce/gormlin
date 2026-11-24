package introspect

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
)

func TestLogRangesKeepExactSearchAndTail(t *testing.T) {
	dir := t.TempDir()
	active := filepath.Join(dir, "gormlin.log.jsonl")
	recent, old := active+".segment-30-40.gz", active+".segment-10-20.gz"
	const (
		lower = "2026-11-24T01:00:00Z"
		upper = "2026-11-24T04:00:00Z"
		after = "2026-11-24T06:00:00Z"
	)
	lowerLine := logTestRecord(lower, "delayed")
	upperLine := logTestRecord(upper, "hi2")
	activeLine := logTestRecord("2026-11-24T05:00:00Z", "active")
	writeLogTestFile(t, active, []byte(activeLine+"\n"))
	writeLogTestFile(t, recent, gzipLogTestRecords(t, logTestRecord("2026-11-24T03:00:00Z", "hi1"), upperLine, lowerLine))
	writeLogTestFile(t, old, gzipLogTestRecords(t, logTestRecord("2026-11-24T00:00:00Z", "old")))
	info := diag.RetentionInfo{
		Directory: dir, ActivePath: active,
		Segments: []diag.LogSegment{{Path: old, Compressed: true}, {Path: recent, Compressed: true}},
	}
	files, err := logFiles(info)
	if err != nil {
		t.Fatal(err)
	}

	check := func(filter, since, until string, expected scanStats, want ...string) {
		t.Helper()
		window, err := parseLogWindow(since, until)
		if err != nil {
			t.Fatal(err)
		}
		var progress []int
		var last scanStats
		lines, stats, err := scanLogs(context.Background(), files, 1, regexp.MustCompile(filter), window,
			func(processed, total int, stats scanStats) {
				if total != 3 {
					t.Fatalf("progress total = %d, want 3", total)
				}
				progress = append(progress, processed)
				last = stats
			})
		if err != nil || !slices.Equal(lines, want) || stats != expected {
			t.Fatalf("filter %q since %q until %q: lines=%q stats=%+v err=%v, want lines=%q stats=%+v", filter, since, until, lines, stats, err, want, expected)
		}
		if !slices.Equal(progress, []int{0, 1, 2, 3}) || last != stats {
			t.Fatalf("progress=%v last=%+v, want [0 1 2 3] last=%+v", progress, last, stats)
		}
	}
	check("hi", lower, upper, scanStats{opened: 3, matches: 2}, upperLine)
	check("delayed", lower, lower, scanStats{opened: 2, skipped: 1, matches: 1}, lowerLine)
	check("hi2", upper, upper, scanStats{opened: 2, skipped: 1, matches: 1}, upperLine)
	check(".", after, "", scanStats{opened: 1, skipped: 2})
	check(".", "", "2026-11-23T23:59:59Z", scanStats{opened: 1, skipped: 2})

	source := func(context.Context) (diag.RetentionInfo, error) { return info, nil }
	search, err := runLogs(context.Background(), familyRequest{Mode: "search", Filter: ".", Since: after}, source)
	if err != nil {
		t.Fatal(err)
	}
	var searchResult struct {
		Lines   []string
		Matches *int
	}
	if err := json.Unmarshal([]byte(search.Content), &searchResult); err != nil {
		t.Fatal(err)
	}
	if searchResult.Matches == nil || *searchResult.Matches != 0 || len(searchResult.Lines) != 0 {
		t.Fatalf("warm search returned %s, want zero matches", search.Content)
	}

	result, err := runLogs(context.Background(), familyRequest{Mode: "tail", Limit: "2"}, source)
	if err != nil {
		t.Fatal(err)
	}
	var tail struct {
		Lines []string
		Total int `json:"total_lines"`
	}
	if err := json.Unmarshal([]byte(result.Content), &tail); err != nil {
		t.Fatal(err)
	}
	if tail.Total != 5 || !slices.Equal(tail.Lines, []string{lowerLine, activeLine}) {
		t.Fatalf("tail total=%d lines=%q, want 5 and [%q %q]", tail.Total, tail.Lines, lowerLine, activeLine)
	}

	scanned := logTestIdentity(t, old)
	prior := scanned.info
	replacement := old + ".replacement"
	newLine := logTestRecord(after, "new")
	writeLogTestFile(t, replacement, gzipLogTestRecords(t, newLine))
	if err := os.Chtimes(replacement, prior.ModTime(), prior.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, old+".retired"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, old); err != nil {
		t.Fatal(err)
	}
	current := logTestIdentity(t, old).info
	if current.Size() != prior.Size() || !current.ModTime().Equal(prior.ModTime()) || os.SameFile(prior, current) {
		t.Fatal("replacement fixture must have the same size and mtime and a different file identity")
	}
	// A scan carrying the retired handle's snapshot cannot publish its
	// bounds against the replacement, even when it's the same size and mtime.
	stale, ok := logRanges.lookup(old, scanned)
	if !ok {
		t.Fatal("old bounds were not cached")
	}
	logRanges.publish(context.Background(), old, scanned, stale)
	check("new", after, after, scanStats{opened: 2, skipped: 1, matches: 1}, newLine)

	rewritten := logTestRecord("2026-11-24T07:00:00Z", "new")
	writeLogTestFile(t, old, gzipLogTestRecords(t, rewritten))
	if err := os.Chtimes(old, prior.ModTime(), prior.ModTime()); err != nil {
		t.Fatal(err)
	}
	check("new", "2026-11-24T07:00:00Z", "", scanStats{opened: 2, skipped: 1, matches: 1}, rewritten)
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	check("new", after, after, scanStats{opened: 1, skipped: 1, unavailable: 1})
}

func TestLogRangesRejectIncompleteScans(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "logs.jsonl.segment-10-20.gz")
	const old = "2026-11-24T01:00:00Z"
	record := logTestRecord(old, "old")
	valid := gzipLogTestRecords(t, record, record)
	window, err := parseLogWindow("2026-11-24T06:00:00Z", "")
	if err != nil {
		t.Fatal(err)
	}
	files := []logFile{{path: path, compressed: true, closed: true}}
	scan := func(ctx context.Context, filter interface{ MatchString(string) bool }) (scanStats, error) {
		t.Helper()
		_, stats, err := scanLogs(ctx, files, 1, filter, window, nil)
		return stats, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writeLogTestFile(t, path, valid)
	if _, err := scan(ctx, logTestFilter(func(string) bool {
		cancel()
		return true
	})); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled scan returned %v", err)
	}
	if stats, err := scan(context.Background(), nil); err != nil || stats != (scanStats{opened: 1}) {
		t.Fatalf("after cancellation: stats=%+v err=%v, want one open", stats, err)
	}

	corrupt := bytes.Clone(valid)
	corrupt[len(corrupt)-8] ^= 0xff // Bad CRC, after all records.
	writeLogTestFile(t, path, corrupt)
	for i := 0; i < 2; i++ {
		if stats, err := scan(context.Background(), nil); !errors.Is(err, gzip.ErrChecksum) || stats != (scanStats{opened: 1}) {
			t.Fatalf("corrupt scan %d: stats=%+v err=%v, want one open and checksum failure", i, stats, err)
		}
	}

	writeLogTestFile(t, path, gzipLogTestRecords(t, record, "malformed", `{"msg":"unstamped"}`))
	for i := 0; i < 2; i++ {
		if stats, err := scan(context.Background(), nil); err != nil || stats != (scanStats{opened: 1, malformed: 1, unknownTime: 1}) {
			t.Fatalf("unstamped scan %d: stats=%+v err=%v, want unchanged diagnostic counts", i, stats, err)
		}
	}
}

type logTestFilter func(string) bool

func (f logTestFilter) MatchString(line string) bool { return f(line) }

func logTestRecord(stamp, msg string) string {
	return `{"time":"` + stamp + `","msg":"` + msg + `"}`
}

func writeLogTestFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0600); err != nil {
		t.Fatal(err)
	}
}

func logTestIdentity(t *testing.T, path string) logIdentity {
	t.Helper()
	file, info, err := openRegular(path)
	if err != nil {
		t.Fatal(err)
	}
	identity, verified := identifyLog(file, info)
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if !verified {
		t.Fatalf("cannot verify fixture identity for %s", path)
	}
	return identity
}

func gzipLogTestRecords(t *testing.T, records ...string) []byte {
	t.Helper()
	var packed bytes.Buffer
	// Fixed record lengths produce equal-sized files regardless of timestamps.
	writer, err := gzip.NewWriterLevel(&packed, gzip.NoCompression)
	if err != nil {
		t.Fatal(err)
	}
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
