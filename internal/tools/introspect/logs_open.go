package introspect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
)

// openLogReader wraps file for reading. Every Read checks ctx, so a cancel
// lands inside a gzip stream and not only between segments. bytesRead, when
// non-nil, accumulates the bytes taken from disk.
func openLogReader(ctx context.Context, file *os.File, compressed bool, bytesRead *int64) (io.ReadCloser, error) {
	raw := &cancelLogReader{ctx: ctx, Reader: file, count: bytesRead}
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
	count *int64
}

func (r *cancelLogReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.Reader.Read(p)
	if r.count != nil {
		*r.count += int64(n)
	}
	return n, err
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

// lineTime reads the timestamp of a matched line. Gormlin's own JSON records
// start with {"time":"..."}, which is read without decoding the line.
func lineTime(line []byte) (time.Time, bool) {
	const prefix = `{"time":"`
	if rest, ok := bytes.CutPrefix(line, []byte(prefix)); ok {
		if end := bytes.IndexByte(rest, '"'); end > 0 && end <= 40 {
			if stamp, err := time.Parse(time.RFC3339Nano, string(rest[:end])); err == nil {
				return stamp, true
			}
		}
	}
	return logTimestamp(string(line))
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
