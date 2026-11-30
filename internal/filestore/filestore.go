// Package filestore is Gormlin's only storage primitive besides the Palace:
// JSON files replaced whole and append-only JSONL files under the data root
// (transcripts, settings, usage, jobs). Each file has exactly one owning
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
// old file or the new one, never a mix. A rename refused because a reader still
// has the old file open is retried for a bounded time (replace_retry.go).
func (s *Store) WriteJSON(rel string, v any) error {
	_, err := s.writeJSON(rel, v, false, nil)
	return err
}

// WriteJSONWithReplacementProbe additionally reports a trusted, specific
// pre-rename Windows sharing denial. True means rename was not entered; all
// other errors remain unqualified, including a later rename failure.
func (s *Store) WriteJSONWithReplacementProbe(rel string, v any) (bool, error) {
	return s.writeJSON(rel, v, true, nil)
}

func (s *Store) writeJSON(rel string, v any, probe bool, afterProbe func()) (bool, error) {
	prepared, err := s.PrepareJSON(rel, v)
	if err != nil {
		return false, err
	}
	return prepared.replace(probe, afterProbe)
}

// PreparedJSON is a JSON file already written and synced beside its destination under a temporary name, and not
// yet in place: no reader can see it until Replace renames it over the destination. An owner that serializes its
// writes with a lock prepares the file before taking the lock, so only the rename runs under it; the write and
// its sync are the slow part (tens to hundreds of milliseconds on Windows), the rename is not.
type PreparedJSON struct {
	s    *Store
	tmp  string
	path string
	rel  string
	size int
	used bool
}

// PrepareJSON does everything WriteJSON does except the final rename: encode v, write it to a temp file in rel's
// folder and sync it. Its errors are WriteJSON's, and after one nothing is left behind. The caller must end the
// result with Replace or Discard.
func (s *Store) PrepareJSON(rel string, v any) (*PreparedJSON, error) {
	path, err := s.Path(rel)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", rel, err)
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("%s would be %d bytes, over the %d-byte file bound", rel, len(data), MaxFileBytes)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create folder for %s: %w", rel, err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return nil, fmt.Errorf("create temp file for %s: %w", rel, err)
	}
	_, err = tmp.Write(append(data, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return nil, fmt.Errorf("write %s: %w", rel, err)
	}
	return &PreparedJSON{s: s, tmp: tmp.Name(), path: path, rel: rel, size: len(data) + 1}, nil
}

// Rel is the data-root-relative file this prepared JSON replaces.
func (p *PreparedJSON) Rel() string { return p.rel }

// ReplaceWithProbe puts the prepared file in place exactly as WriteJSONWithReplacementProbe would, with the same
// result and errors. It can be used once; on failure the temp file is removed.
func (p *PreparedJSON) ReplaceWithProbe() (bool, error) { return p.replace(true, nil) }

func (p *PreparedJSON) replace(probe bool, afterProbe func()) (bool, error) {
	if p.used {
		return false, fmt.Errorf("replace %s: its prepared file was already used", p.rel)
	}
	p.used = true
	blocked, err := p.s.replaceRetry(p.tmp, p.path, p.rel, probe, afterProbe)
	if blocked {
		_ = os.Remove(p.tmp)
		return true, fmt.Errorf("replace %s was blocked before rename: %w", p.rel, err)
	}
	if err != nil {
		_ = os.Remove(p.tmp)
		return false, fmt.Errorf("write %s: %w", p.rel, err)
	}
	syncDir(filepath.Dir(p.path))
	return false, nil
}

// Discard removes a prepared file that will not be put in place. After Replace, or a second time, it does nothing.
// A temp file that cannot be removed is logged with its path: it is a leftover nobody else will clean up.
func (p *PreparedJSON) Discard() {
	if p == nil || p.used {
		return
	}
	p.used = true
	if err := os.Remove(p.tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		p.s.log.Warn("filestore temp file not removed", "module", "filestore", "path", p.rel, "temp", filepath.Base(p.tmp),
			"cause", err.Error(), "effect", fmt.Sprintf("a leftover file of %d bytes beside %s", p.size, p.rel))
	}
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
	data, err := encodeJSONLLine(rel, v)
	if err != nil {
		return err
	}
	_, err = s.appendJSONL(rel, append(data, '\n'))
	return err
}

func (s *Store) appendJSONL(rel string, data []byte) (uncertain bool, err error) {
	path, err := s.Path(rel)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, fmt.Errorf("create folder for %s: %w", rel, err)
	}
	file, err := s.openForAppend(rel, path) // retries a Windows sharing refusal (append_retry.go)
	if err != nil {
		return false, fmt.Errorf("open %s: %w", rel, err)
	}
	defer file.Close()
	if err := s.cutTornTail(rel, file); err != nil {
		return false, err
	}
	if _, err := file.Seek(0, io.SeekEnd); err != nil {
		return false, fmt.Errorf("seek %s: %w", rel, err)
	}
	if n, err := file.Write(data); err != nil {
		return n > 0, fmt.Errorf("append %s: %w", rel, err)
	}
	if err := file.Sync(); err != nil {
		return true, fmt.Errorf("sync %s: %w", rel, err)
	}
	return false, nil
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
	s.log.Warn("filestore torn line cut", "module", "filestore", "path", rel, "dropped_bytes", info.Size()-keep, "cause", "interrupted write", "effect", "incomplete final line dropped")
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
	return s.readJSONL(rel, file, fn)
}

func (s *Store) readJSONL(rel string, input io.Reader, fn func(line []byte) error) error {
	reader := bufio.NewReaderSize(input, 64<<10)
	for n := 1; ; n++ {
		line, readErr := readLine(reader)
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return fmt.Errorf("read %s line %d: %w", rel, n, readErr)
		}
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				s.log.Warn("filestore torn line skipped", "module", "filestore", "path", rel, "line", n, "bytes", len(line), "cause", "interrupted write", "effect", "incomplete final line ignored")
				return nil
			}
			if err := fn(line[:len(line)-1]); err != nil {
				return fmt.Errorf("%s line %d: %w", rel, n, err)
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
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
