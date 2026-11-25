package introspect

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
)

const (
	maxLogLineBytes = 2 << 20
	cancelEveryN    = 1024 // lines between cancellation checks inside a file
)

// Why a scan ended before every file was read.
const (
	stoppedByLimit    = "limit"
	stoppedByDeadline = "deadline"
	stoppedByCancel   = "cancel"
)

type lineMatcher interface{ Match([]byte) bool }

type scanStats struct {
	matches     int
	unknownTime int
	unavailable int
	opened      int   // files read
	skipped     int   // excluded by name/time range without being opened
	bytes       int64 // bytes read from disk
	stoppedBy   string
}

// logScanProgress reports cumulative stats at entry and after each file.
// It runs on the scanner goroutine and should return promptly.
type logScanProgress func(processed, total int, stats scanStats)

// scanLogs reads files (newest first) until limit lines are collected, ctx
// ends or the files run out. Cancel and deadline return what was found so far
// with stats.stoppedBy set; only real read failures return an error. Lines
// come back newest first.
func scanLogs(ctx context.Context, files []logFile, limit int, filter lineMatcher, window logWindow, progress logScanProgress) ([]string, scanStats, error) {
	lines := make([]string, 0, limit)
	var total scanStats
	if progress != nil {
		progress(0, len(files), total)
	}
	for index, file := range files {
		if reason := stopReason(ctx); reason != "" {
			total.stoppedBy = reason
			break
		}
		if window.skips(files, index) {
			total.skipped++
			continue
		}
		if len(lines) >= limit {
			total.stoppedBy = stoppedByLimit
			break
		}
		found, stats, err := scanOneLog(ctx, file, limit-len(lines), filter, window)
		total.matches += stats.matches
		total.unknownTime += stats.unknownTime
		total.unavailable += stats.unavailable
		total.opened += stats.opened
		total.bytes += stats.bytes
		lines = append(lines, found...)
		if progress != nil {
			progress(index+1, len(files), total)
		}
		if err != nil {
			if reason := stopReason(ctx); reason != "" {
				total.stoppedBy = reason
				break
			}
			return nil, total, err
		}
	}
	if total.stoppedBy == "" && total.matches > len(lines) {
		total.stoppedBy = stoppedByLimit // older matches inside the last file read were dropped
	}
	return lines, total, nil
}

func stopReason(ctx context.Context) string {
	switch err := ctx.Err(); {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return stoppedByDeadline
	default:
		return stoppedByCancel
	}
}

// scanOneLog returns the newest keep matching lines of one file, newest first.
// On cancel it returns the matches seen so far together with the context error.
func scanOneLog(ctx context.Context, item logFile, keep int, filter lineMatcher, window logWindow) (_ []string, stats scanStats, scanErr error) {
	file, _, err := openRegular(item.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, scanStats{unavailable: 1}, nil
	}
	if err != nil {
		return nil, stats, err
	}
	stats.opened = 1
	reader, err := openLogReader(ctx, file, item.compressed, &stats.bytes)
	if err != nil {
		return nil, stats, err
	}
	defer func() {
		if err := reader.Close(); err != nil {
			scanErr = errors.Join(scanErr, fmt.Errorf("close Gormlin log: %w", err))
		}
	}()
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLogLineBytes)
	ring := newLineRing(keep)
	seen := 0
	for scanner.Scan() {
		if seen++; seen%cancelEveryN == 0 {
			if err := ctx.Err(); err != nil {
				return ring.newestFirst(), stats, err
			}
		}
		line := scanner.Bytes()
		if len(line) == 0 || (filter != nil && !filter.Match(line)) {
			continue
		}
		if window.enabled {
			stamp, usable := lineTime(line)
			if !usable {
				stats.unknownTime++
				continue
			}
			if !window.contains(stamp) {
				continue
			}
		}
		stats.matches++
		ring.add(line)
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return ring.newestFirst(), stats, ctx.Err()
		}
		return nil, stats, fmt.Errorf("scan Gormlin log line: %w", err)
	}
	return ring.newestFirst(), stats, nil
}

// lineRing keeps the last n lines added, reusing its buffers.
type lineRing struct {
	buf   [][]byte
	next  int
	count int
}

func newLineRing(n int) *lineRing { return &lineRing{buf: make([][]byte, n)} }

func (r *lineRing) add(line []byte) {
	r.buf[r.next] = append(r.buf[r.next][:0], line...)
	r.next = (r.next + 1) % len(r.buf)
	if r.count < len(r.buf) {
		r.count++
	}
}

func (r *lineRing) newestFirst() []string {
	out := make([]string, 0, r.count)
	for i := 1; i <= r.count; i++ {
		out = append(out, string(r.buf[(r.next-i+len(r.buf))%len(r.buf)]))
	}
	return out
}
