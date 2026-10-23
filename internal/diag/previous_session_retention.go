package diag

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
)

func readPreviousTail(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > PreviousLogReadLimit {
		maxBytes = PreviousLogReadLimit
	}
	active, err := readRetainedTail(path, maxBytes, false)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	reverse := make([][]byte, 0, 8)
	if len(active) > 0 {
		reverse = append(reverse, active)
	}
	remaining := maxBytes - int64(len(active))
	if remaining <= 0 {
		return active, nil
	}
	info, err := InspectRetention(path, DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge)
	if errors.Is(err, os.ErrNotExist) {
		return active, nil
	}
	if err != nil {
		return nil, err
	}
	for _, segment := range info.Segments {
		if remaining <= 0 {
			break
		}
		part, readErr := readRetainedTail(segment.Path, remaining, segment.Compressed)
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return nil, readErr
		}
		if len(part) == 0 {
			continue
		}
		reverse = append(reverse, part)
		remaining -= int64(len(part))
	}
	var result []byte
	for i := len(reverse) - 1; i >= 0; i-- {
		result = append(result, reverse[i]...)
	}
	return result, nil
}

func readRetainedTail(path string, maxBytes int64, compressed bool) ([]byte, error) {
	file, err := openRetainedLog(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var source io.Reader = file
	if compressed {
		reader, err := gzip.NewReader(file)
		if err != nil {
			return nil, fmt.Errorf("open compressed previous log segment: %w", err)
		}
		defer reader.Close()
		source = reader
	}
	return readStreamTail(source, maxBytes)
}

func openRetainedLog(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, fmt.Errorf("previous log path is not a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("previous log path changed during open")
	}
	return file, nil
}

func readStreamTail(source io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, nil
	}
	limit := int(maxBytes)
	tail := make([]byte, 0, limit)
	buffer := make([]byte, 64<<10)
	var total int64
	for {
		read, err := source.Read(buffer)
		if read > 0 {
			total += int64(read)
			tail = append(tail, buffer[:read]...)
			if len(tail) > limit {
				tail = append(tail[:0], tail[len(tail)-limit:]...)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if total > maxBytes {
		newline := bytes.IndexByte(tail, '\n')
		if newline < 0 {
			return nil, nil
		}
		tail = tail[newline+1:]
	}
	return tail, nil
}
