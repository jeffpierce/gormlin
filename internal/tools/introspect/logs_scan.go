package introspect

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
)

const maxLogLineBytes = 2 << 20

type scanStats struct {
	matches     int
	malformed   int
	unknownTime int
	unavailable int
	opened      int // opened for a content scan
	skipped     int // verified and excluded before reading contents
}

// logScanProgress reports cumulative stats at entry and after each attempted file.
// It runs on the scanner goroutine and should return promptly.
type logScanProgress func(processed, total int, stats scanStats)

func scanLogs(ctx context.Context, files []logFile, limit int, filter interface{ MatchString(string) bool }, window logWindow, progress logScanProgress) ([]string, scanStats, error) {
	lines := make([]string, 0, limit)
	var total scanStats
	if progress != nil {
		progress(0, len(files), total)
	}
	for index, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, total, err
		}
		keep := limit - len(lines)
		found, stats, err := scanOneLog(ctx, file, keep, filter, window)
		total.matches += stats.matches
		total.malformed += stats.malformed
		total.unknownTime += stats.unknownTime
		total.unavailable += stats.unavailable
		total.opened += stats.opened
		total.skipped += stats.skipped
		if progress != nil {
			progress(index+1, len(files), total)
		}
		if err != nil {
			return nil, total, err
		}
		for _, line := range found {
			if len(lines) == limit {
				break
			}
			lines = append(lines, line)
		}
	}
	return lines, total, ctx.Err()
}

func scanOneLog(ctx context.Context, item logFile, keep int, filter interface{ MatchString(string) bool }, window logWindow) (_ []string, stats scanStats, scanErr error) {
	file, info, err := openRegular(item.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, scanStats{unavailable: 1}, nil
	}
	if err != nil {
		return nil, stats, err
	}

	var identity logIdentity
	var bounds logRange
	learnBounds := false
	if item.closed && window.enabled {
		var verified bool
		identity, verified = identifyLog(file, info)
		if verified {
			cached, found := logRanges.lookup(item.path, identity)
			if found && cached.outside(window) {
				if err := file.Close(); err != nil {
					return nil, stats, fmt.Errorf("close Gormlin log after validating cached range: %w", err)
				}
				stats.skipped = 1
				return nil, stats, ctx.Err()
			}
			learnBounds = !found
		}
	}
	stats.opened = 1
	reader, err := openLogReader(ctx, file, item.compressed)
	if err != nil {
		return nil, stats, err
	}
	defer func() {
		if err := reader.Close(); err != nil {
			scanErr = errors.Join(scanErr, fmt.Errorf("close Gormlin log: %w", err))
		}
		if scanErr == nil && learnBounds && bounds.set && ctx.Err() == nil {
			logRanges.publish(ctx, item.path, identity, bounds)
		}
	}()
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), maxLogLineBytes)
	selected := make([]string, 0, keep)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return nil, stats, err
		}
		line := scanner.Text()
		if line == "" {
			continue
		}
		textLog := strings.HasPrefix(strings.TrimSpace(line), "time=") || strings.HasPrefix(strings.TrimSpace(line), "level=")
		if !json.Valid([]byte(line)) && !textLog {
			stats.malformed++
			learnBounds = false
			continue
		}
		var stamp time.Time
		var usable bool
		checked := learnBounds
		if checked {
			stamp, usable = logTimestamp(line)
			// Leave malformed or unstamped segments on the normal scan path
			// so their diagnostic counts retain the same meaning.
			learnBounds = usable
			if usable {
				bounds.include(stamp)
			}
		}
		if filter != nil && !filter.MatchString(line) {
			continue
		}
		if window.enabled {
			if !checked {
				stamp, usable = logTimestamp(line)
			}
			if !usable {
				stats.unknownTime++
				continue
			}
			if (!window.since.IsZero() && stamp.Before(window.since)) || (!window.until.IsZero() && stamp.After(window.until)) {
				continue
			}
		}
		stats.matches++
		if keep > 0 {
			if len(selected) < keep {
				selected = append(selected, line)
			} else {
				copy(selected, selected[1:])
				selected[len(selected)-1] = line
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, stats, fmt.Errorf("scan Gormlin log line: %w", err)
	}
	for left, right := 0, len(selected)-1; left < right; left, right = left+1, right-1 {
		selected[left], selected[right] = selected[right], selected[left]
	}
	return selected, stats, nil
}

func openLogReader(ctx context.Context, file *os.File, compressed bool) (io.ReadCloser, error) {
	raw := cancelLogReader{ctx: ctx, Reader: file}
	if !compressed {
		return &joinedReadCloser{Reader: raw, closers: []io.Closer{file}}, nil
	}
	reader, err := gzip.NewReader(raw)
	if err != nil {
		return nil, fmt.Errorf("open compressed Gormlin log segment: %w", errors.Join(err, file.Close()))
	}
	return &joinedReadCloser{Reader: reader, closers: []io.Closer{reader, file}}, nil
}

type cancelLogReader struct {
	ctx context.Context
	io.Reader
}

func (r cancelLogReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func openRegular(path string) (*os.File, os.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("Gormlin log path is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("Gormlin log path changed during open")
	}
	return file, after, nil
}

func regularFileSize(path string) (int64, bool, error) {
	file, info, err := openRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	_ = file.Close()
	return info.Size(), true, nil
}

type joinedReadCloser struct {
	io.Reader
	closers []io.Closer
}

func (r *joinedReadCloser) Close() error {
	var first error
	for _, closer := range r.closers {
		if err := closer.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func logTimestamp(line string) (time.Time, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &fields); err != nil {
		for _, field := range strings.Fields(line) {
			if !strings.HasPrefix(field, "time=") {
				continue
			}
			value := strings.TrimPrefix(field, "time=")
			if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				}
			}
			stamp, err := time.Parse(time.RFC3339Nano, value)
			return stamp, err == nil
		}
		return time.Time{}, false
	}
	for _, key := range []string{"time", "timestamp", "created_at"} {
		raw, ok := fields[key]
		if !ok {
			continue
		}
		var value string
		if json.Unmarshal(raw, &value) == nil {
			stamp, err := time.Parse(time.RFC3339Nano, value)
			if err == nil {
				return stamp, true
			}
		}
	}
	return time.Time{}, false
}
