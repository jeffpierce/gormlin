package introspect

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// logSearchBudget bounds one search or tail. Hitting it returns what was
// found with stopped_by=deadline instead of holding the turn.
const logSearchBudget = 30 * time.Second

// searchLogs runs mode=search: matches newest first, stopping at the limit.
func searchLogs(ctx context.Context, req familyRequest, filter lineMatcher, files []logFile, limit int, window logWindow, started time.Time, progress logScanProgress) (map[string]any, scanStats, int, error) {
	scanCtx, cancel := context.WithTimeout(ctx, logSearchBudget)
	defer cancel()
	lines, stats, err := scanLogs(scanCtx, files, limit, filter, window, progress)
	if err != nil {
		return nil, stats, 0, err
	}
	lines, redacted := redactLogLines(lines)
	payload := map[string]any{"mode": "search", "filter_length": utf8.RuneCountInString(req.Filter), "since": optionalTime(window.since, req.Since), "until": optionalTime(window.until, req.Until), "limit": limit, "matches": stats.matches, "lines": stringsToAny(lines), "truncated": stats.stoppedBy != ""}
	addCoverage(payload, len(files), stats, started)
	return payload, stats, redacted, nil
}

// tailLogs runs mode=tail: the newest lines, oldest first.
func tailLogs(ctx context.Context, files []logFile, limit int, started time.Time, progress logScanProgress) (map[string]any, scanStats, int, error) {
	scanCtx, cancel := context.WithTimeout(ctx, logSearchBudget)
	defer cancel()
	lines, stats, err := scanLogs(scanCtx, files, limit, nil, logWindow{}, progress)
	if err != nil {
		return nil, stats, 0, err
	}
	for left, right := 0, len(lines)-1; left < right; left, right = left+1, right-1 {
		lines[left], lines[right] = lines[right], lines[left]
	}
	lines, redacted := redactLogLines(lines)
	payload := map[string]any{"mode": "tail", "limit": limit, "lines": stringsToAny(lines), "truncated": stats.stoppedBy != ""}
	addCoverage(payload, len(files), stats, started)
	return payload, stats, redacted, nil
}

// redactLogLines masks credentials in the lines being returned. Only the few
// returned lines are examined, never the lines scanned.
func redactLogLines(lines []string) ([]string, int) {
	redacted := 0
	for i, line := range lines {
		if safe, count := diag.RedactText(line); count > 0 {
			lines[i] = safe
			redacted++
		}
	}
	return lines, redacted
}

// addCoverage says how much of the retained history this answer covers.
func addCoverage(payload map[string]any, total int, stats scanStats, started time.Time) {
	coverage := map[string]any{
		"segments_total": total, "segments_scanned": stats.opened, "segments_skipped": stats.skipped,
		"segments_unavailable": stats.unavailable, "bytes_read": stats.bytes,
		"elapsed_ms": time.Since(started).Milliseconds(), "complete": stats.stoppedBy == "",
	}
	if stats.stoppedBy != "" {
		coverage["stopped_by"] = stats.stoppedBy
	}
	payload["coverage"] = coverage
	unread := total - stats.opened - stats.skipped - stats.unavailable
	switch stats.stoppedBy {
	case stoppedByLimit:
		appendNote(payload, fmt.Sprintf("Stopped at the line limit (%d) after reading %d of %d files, newest first; %d older file(s) were not read, and older lines may also have been dropped from the last file read. Raise limit, or narrow with since/until, to see more.", payload["limit"], stats.opened, total, unread))
	case stoppedByDeadline:
		appendNote(payload, fmt.Sprintf("Stopped at the %d s search budget after reading %d of %d files, newest first; %d older file(s) were not read. Narrow with since/until or a tighter filter.", int(logSearchBudget.Seconds()), stats.opened, total, unread))
	case stoppedByCancel:
		appendNote(payload, fmt.Sprintf("Search was cancelled after reading %d of %d files, newest first.", stats.opened, total))
	}
}
