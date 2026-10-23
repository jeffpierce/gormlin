package diag

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// LogSegment describes a retained, closed log segment. Legacy numbered files
// are reported as uncompressed until a retained sink migrates them.
type LogSegment struct {
	Path              string
	Start             time.Time
	End               time.Time
	CompressedBytes   int64
	UncompressedBytes int64
	BytesOnDisk       int64
	Compressed        bool
}

// RetentionInfo is a read-only snapshot used by operator and agent surfaces.
type RetentionInfo struct {
	ActivePath      string
	Directory       string
	Segments        []LogSegment
	Oldest          time.Time
	CompressedBytes int64
	StoredBytes     int64
	BudgetBytes     int64
	MaxAge          time.Duration
	Keeping         time.Duration
}

// InspectRetention enumerates the current file and all retained segments for
// path. It only reads Gormlin's exact active path and its owned segment names.
func InspectRetention(path string, budgetBytes int64, maxAge time.Duration) (RetentionInfo, error) {
	if path == "" {
		return RetentionInfo{}, errors.New("diag: retention path is empty")
	}
	if budgetBytes <= 0 {
		budgetBytes = DefaultLogRetentionBudgetBytes
	}
	if maxAge <= 0 {
		maxAge = DefaultLogRetentionAge
	}
	info := RetentionInfo{ActivePath: path, Directory: filepath.Dir(path), BudgetBytes: budgetBytes, MaxAge: maxAge}
	entries, err := os.ReadDir(info.Directory)
	if err != nil {
		return RetentionInfo{}, fmt.Errorf("diag: read log directory: %w", err)
	}
	base := filepath.Base(path)
	for _, entry := range entries {
		name := entry.Name()
		segment, ok, err := inspectSegment(info.Directory, base, name)
		if err != nil {
			return RetentionInfo{}, err
		}
		if !ok {
			continue
		}
		info.Segments = append(info.Segments, segment)
		info.CompressedBytes += segment.CompressedBytes
		info.StoredBytes += segment.BytesOnDisk
		if info.Oldest.IsZero() || segment.Start.Before(info.Oldest) {
			info.Oldest = segment.Start
		}
	}
	activeStart, err := activeLogStart(info.ActivePath)
	if err != nil {
		return RetentionInfo{}, err
	}
	if !activeStart.IsZero() && (info.Oldest.IsZero() || activeStart.Before(info.Oldest)) {
		info.Oldest = activeStart
	}
	sort.Slice(info.Segments, func(i, j int) bool {
		a, b := info.Segments[i], info.Segments[j]
		if !a.End.Equal(b.End) {
			return a.End.After(b.End)
		}
		aIndex, bIndex := legacySegmentIndex(path, a.Path), legacySegmentIndex(path, b.Path)
		if aIndex > 0 && bIndex > 0 {
			return aIndex < bIndex
		}
		return a.Path > b.Path
	})
	if !info.Oldest.IsZero() && time.Since(info.Oldest) > 0 {
		info.Keeping = time.Since(info.Oldest)
	}
	return info, nil
}

func activeLogStart(path string) (time.Time, error) {
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("diag: inspect active log: %w", err)
	}
	if !before.Mode().IsRegular() {
		return time.Time{}, nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("diag: open active log: %w", err)
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		if err != nil {
			return time.Time{}, fmt.Errorf("diag: stat active log: %w", err)
		}
		return time.Time{}, fmt.Errorf("diag: active log path changed during inspection")
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	for scanner.Scan() {
		if stamp, ok := logLineTime(scanner.Text()); ok {
			return stamp, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return time.Time{}, fmt.Errorf("diag: read active log timestamp: %w", err)
	}
	return after.ModTime().UTC(), nil
}

func logLineTime(line string) (time.Time, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &fields) == nil {
		for _, key := range []string{"time", "timestamp", "created_at"} {
			var value string
			if json.Unmarshal(fields[key], &value) == nil {
				if stamp, err := time.Parse(time.RFC3339Nano, value); err == nil {
					return stamp, true
				}
			}
		}
		return time.Time{}, false
	}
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

func inspectSegment(dir, base, name string) (LogSegment, bool, error) {
	prefix := base + ".segment-"
	if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".gz") {
		start, end, ok := parseSegmentRange(strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".gz"))
		if !ok {
			return LogSegment{}, false, nil
		}
		path := filepath.Join(dir, name)
		linkInfo, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return LogSegment{}, false, nil
		}
		if err != nil {
			return LogSegment{}, false, fmt.Errorf("diag: inspect retained segment: %w", err)
		}
		if !linkInfo.Mode().IsRegular() {
			return LogSegment{}, false, nil
		}
		file, err := os.Open(path)
		if errors.Is(err, os.ErrNotExist) {
			return LogSegment{}, false, nil
		}
		if err != nil {
			return LogSegment{}, false, fmt.Errorf("diag: open retained segment: %w", err)
		}
		stat, statErr := file.Stat()
		uncompressed := gzipISize(file, stat)
		closeErr := file.Close()
		if statErr != nil {
			return LogSegment{}, false, fmt.Errorf("diag: stat retained segment: %w", statErr)
		}
		if closeErr != nil {
			return LogSegment{}, false, fmt.Errorf("diag: close retained segment: %w", closeErr)
		}
		return LogSegment{Path: path, Start: time.Unix(0, start).UTC(), End: time.Unix(0, end).UTC(), CompressedBytes: stat.Size(), UncompressedBytes: uncompressed, BytesOnDisk: stat.Size(), Compressed: true}, true, nil
	}
	legacyPrefix := base + "."
	if !strings.HasPrefix(name, legacyPrefix) || !decimal(strings.TrimPrefix(name, legacyPrefix)) {
		return LogSegment{}, false, nil
	}
	path := filepath.Join(dir, name)
	stat, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return LogSegment{}, false, nil
	}
	if err != nil {
		return LogSegment{}, false, fmt.Errorf("diag: stat legacy segment: %w", err)
	}
	if !stat.Mode().IsRegular() {
		return LogSegment{}, false, nil
	}
	mod := stat.ModTime().UTC()
	return LogSegment{Path: path, Start: mod, End: mod, UncompressedBytes: stat.Size(), BytesOnDisk: stat.Size(), Compressed: false}, true, nil
}

func parseSegmentRange(value string) (int64, int64, bool) {
	cut := strings.IndexByte(value, '-')
	if cut <= 0 || cut == len(value)-1 {
		return 0, 0, false
	}
	start, errStart := strconv.ParseInt(value[:cut], 10, 64)
	end, errEnd := strconv.ParseInt(value[cut+1:], 10, 64)
	return start, end, errStart == nil && errEnd == nil && end > start
}

func decimal(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func gzipISize(file *os.File, stat os.FileInfo) int64 {
	if stat == nil || stat.Size() < 4 {
		return 0
	}
	var trailer [4]byte
	if _, err := file.ReadAt(trailer[:], stat.Size()-4); err != nil {
		return 0
	}
	return int64(binary.LittleEndian.Uint32(trailer[:]))
}
