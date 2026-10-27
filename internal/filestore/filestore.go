// Package filestore is Gormlin's only storage primitive besides the Palace:
// JSON files replaced whole and append-only JSONL files under the data root
// (docs/sqlite-removal-design-2026-10-27.md). Each file has exactly one owning
// package, and that owner serializes its own writes; filestore adds no locks,
// receipts or digests.
package filestore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Bounds, declared once (implementation directive rule 7). Reaching one is an
// error that names the file, never a silent truncation.
const (
	MaxFileBytes = 256 << 20 // one JSON file read or written whole
	MaxLineBytes = 16 << 20  // one JSONL line (a transcript message may carry 8 MiB)
)

// Store resolves relative paths under one data root.
type Store struct {
	root string
	log  *slog.Logger
}

// New binds a Store to an absolute data root.
func New(root string, log *slog.Logger) (*Store, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("filestore root %q is not absolute", root)
	}
	if log == nil {
		log = slog.Default()
	}
	return &Store{root: filepath.Clean(root), log: log}, nil
}

// Root is the data root this Store writes under.
func (s *Store) Root() string { return s.root }

// Path returns the absolute path of rel, which must stay inside the root.
func (s *Store) Path(rel string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("filestore path %q is not inside the data root", rel)
	}
	return filepath.Join(s.root, clean), nil
}

// WriteJSON replaces rel with v as indented JSON: a temp file in the same
// folder is written, synced and renamed over the old one, so a reader sees the
// old file or the new one, never a mix.
func (s *Store) WriteJSON(rel string, v any) error {
	path, err := s.Path(rel)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", rel, err)
	}
	if len(data) > MaxFileBytes {
		return fmt.Errorf("%s would be %d bytes, over the %d-byte file bound", rel, len(data), MaxFileBytes)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create folder for %s: %w", rel, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", rel, err)
	}
	_, err = tmp.Write(append(data, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write %s: %w", rel, err)
	}
	syncDir(filepath.Dir(path))
	return nil
}

// ReadJSON decodes rel into v. A missing file returns an error that satisfies
// errors.Is(err, os.ErrNotExist); the caller decides what absence means.
func (s *Store) ReadJSON(rel string, v any) error {
	path, err := s.Path(rel)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, MaxFileBytes+1))
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	if len(data) > MaxFileBytes {
		return fmt.Errorf("%s is over the %d-byte file bound", rel, MaxFileBytes)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode %s: %w", rel, err)
	}
	return nil
}

// AppendJSONL appends v to rel as one line and syncs it. A torn final line
// left by a crash is cut off first and logged, so the new line never glues
// onto half of an old one.
func (s *Store) AppendJSONL(rel string, v any) error {
	path, err := s.Path(rel)
	if err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode %s line: %w", rel, err)
	}
	if len(data) > MaxLineBytes {
		return fmt.Errorf("%s line would be %d bytes, over the %d-byte line bound", rel, len(data), MaxLineBytes)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create folder for %s: %w", rel, err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open %s: %w", rel, err)
	}
	defer file.Close()
	if err := s.cutTornTail(rel, file); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return fmt.Errorf("seek %s: %w", rel, err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("append %s: %w", rel, err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", rel, err)
	}
	return nil
}

// cutTornTail truncates the file after its last newline when the final line
// has none (a crash mid-append).
func (s *Store) cutTornTail(rel string, file *os.File) error {
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Size()-1); err != nil {
		return fmt.Errorf("read end of %s: %w", rel, err)
	}
	if last[0] == '\n' {
		return nil
	}
	start := info.Size() - MaxLineBytes - 1
	if start < 0 {
		start = 0
	}
	tail := make([]byte, info.Size()-start)
	if _, err := file.ReadAt(tail, start); err != nil {
		return fmt.Errorf("read torn tail of %s: %w", rel, err)
	}
	keep := start + int64(bytes.LastIndexByte(tail, '\n')+1)
	if err := file.Truncate(keep); err != nil {
		return fmt.Errorf("cut torn tail of %s: %w", rel, err)
	}
	s.log.Warn("filestore torn line cut", "module", "filestore", "path", rel, "dropped_bytes", info.Size()-keep)
	return nil
}

// ReadJSONL calls fn with each complete line of rel in file order. A missing
// file has no lines. A torn final line is skipped and logged.
func (s *Store) ReadJSONL(rel string, fn func(line []byte) error) error {
	path, err := s.Path(rel)
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open %s: %w", rel, err)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 64<<10)
	for n := 1; ; n++ {
		line, readErr := readLine(reader)
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				s.log.Warn("filestore torn line skipped", "module", "filestore", "path", rel, "line", n, "bytes", len(line))
				return nil
			}
			if err := fn(line[:len(line)-1]); err != nil {
				return fmt.Errorf("%s line %d: %w", rel, n, err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("read %s line %d: %w", rel, n, readErr)
		}
	}
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > MaxLineBytes+1 {
			return nil, fmt.Errorf("line over the %d-byte line bound", MaxLineBytes)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// List returns the names of files in relDir that end with ext, sorted. A
// missing folder has no files.
func (s *Store) List(relDir, ext string) ([]string, error) {
	path, err := s.Path(relDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", relDir, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ext) && !strings.HasPrefix(entry.Name(), ".") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// Remove deletes rel; a file that is already gone is not an error.
func (s *Store) Remove(rel string) error {
	path, err := s.Path(rel)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}
	return nil
}

// syncDir makes a rename durable on systems that need the folder synced.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
}
