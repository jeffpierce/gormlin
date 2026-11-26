package conversation

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// An archived transcript is stored gzip-compressed as transcripts/archive/<YYYY-MM>/gen-<hex>.jsonl.gz (flat in
// transcripts/archive/ when it was archived before month folders).
// Text transcripts compress many times over, and an archived one is never appended to, so nothing
// needs random access to it: readers that stream (the parse, the byte scan of a work lookup) read
// through a gzip reader, and the work-replay readers that need a seekable file read an expanded copy
// kept in archive/expanded/. An archive made before compression is a plain .jsonl in the same folder
// and stays readable as it is.
const (
	gzSuffix       = ".gz"
	expandedFolder = "expanded"
	// expandedKeep is how long an expanded copy is kept after it was made before a later expansion
	// removes it. A copy still held open by a reader cannot be removed; it is tried again next time.
	expandedKeep = time.Hour
	// Flat archive temps from the sweep are made outside the conversation lock.
	archiveTempKeep = time.Hour
)

// removeStaleTemps removes what an interrupted compression or expansion left beside dst. A grace period
// in the flat archive keeps recent sweep compression temps that may still be in use.
func removeStaleTemps(dst string, keep time.Duration) {
	stale, err := filepath.Glob(filepath.Join(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp"))
	if err != nil {
		slog.Default().Debug("conversation archive temps could not be listed", "module", "conversation", "destination", dst, "cause", err.Error())
		return
	}
	for _, temp := range stale {
		if keep > 0 {
			info, err := os.Stat(temp)
			if err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					slog.Default().Debug("conversation archive temp could not be read", "module", "conversation", "file", temp, "cause", err.Error())
				}
				continue
			}
			if time.Since(info.ModTime()) < keep {
				continue
			}
		}
		if err := os.Remove(temp); err == nil {
			slog.Default().Debug("conversation archive temp removed", "module", "conversation", "file", temp, "cause", "stale_temp")
		} else if !errors.Is(err, os.ErrNotExist) {
			slog.Default().Debug("conversation archive temp could not be removed", "module", "conversation", "file", temp, "cause", err.Error())
		}
	}
}

// archiveCrashHook is set only by tests, to stop an archive or an unarchive between two of its steps
// the way a crash would: it returns an error and the function returns at once, leaving the files as they are.
var archiveCrashHook func(step string) error

func archiveStepFails(step string) error {
	if archiveCrashHook == nil {
		return nil
	}
	return archiveCrashHook(step)
}

func isGzipPath(path string) bool { return strings.HasSuffix(path, gzSuffix) }

// gzipReadCloser reads the decompressed bytes of a file and closes both layers.
type gzipReadCloser struct {
	*gzip.Reader
	file *os.File
}

func (g *gzipReadCloser) Close() error { return errors.Join(g.Reader.Close(), g.file.Close()) }

// openTranscriptStream opens the transcript at path for reading from the start: the file itself, else
// its compressed archive form path+".gz". compressed says which. A transcript in neither form returns
// the error opening path gave, so callers keep testing it with errors.Is(err, os.ErrNotExist).
func openTranscriptStream(path string) (stream io.ReadCloser, compressed bool, err error) {
	file, err := os.Open(path)
	if err == nil {
		return file, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	gz, gzErr := os.Open(path + gzSuffix)
	if errors.Is(gzErr, os.ErrNotExist) {
		return nil, false, err
	}
	if gzErr != nil {
		return nil, false, gzErr
	}
	reader, readerErr := gzip.NewReader(gz)
	if readerErr != nil {
		return nil, true, errors.Join(fmt.Errorf("open compressed transcript %s: %w", filepath.Base(path+gzSuffix), readerErr), gz.Close())
	}
	return &gzipReadCloser{Reader: reader, file: gz}, true, nil
}

// statTranscript is os.Stat of the transcript at path, else of its compressed form.
func statTranscript(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if gzInfo, gzErr := os.Stat(path + gzSuffix); gzErr == nil {
			return gzInfo, nil
		}
	}
	return info, err
}

// archivedForms says which stored forms of an archived transcript exist at the plain path.
func archivedForms(plainPath string) (plain, gz bool, err error) {
	if _, statErr := os.Stat(plainPath); statErr == nil {
		plain = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, false, statErr
	}
	if _, statErr := os.Stat(plainPath + gzSuffix); statErr == nil {
		gz = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, false, statErr
	}
	return plain, gz, nil
}

// shadowedArchiveCopy reports whether the compressed transcript plainName in dir is a leftover duplicate:
// an interrupted archive leaves the compressed copy beside the active transcript, an interrupted unarchive
// leaves it beside the restored one, and a plain archive of the same conversation wins over a compressed one.
// The active (or plain) one is the conversation's transcript, so listings and scans skip the duplicate.
func shadowedArchiveCopy(dir, plainName string) bool {
	if _, err := os.Stat(filepath.Join(dir, plainName)); err == nil {
		return true
	}
	if root := archiveRootOf(dir); isArchiveRoot(root) { // the archive or one of its month folders
		if _, err := os.Stat(filepath.Join(filepath.Dir(root), plainName)); err == nil {
			return true
		}
		if dir != root {
			return shadowedMonthlyArchive(dir, plainName)
		}
		if monthDir := indexedArchiveDir(root, plainName); monthDir != root {
			_, err := statTranscript(filepath.Join(monthDir, plainName))
			return err == nil
		}
	}
	return false
}

// copyThroughTemp writes the bytes the transform produces from src to a temporary file beside dst, syncs
// it and renames it over dst, so dst is whole or absent. It returns the bytes read from src and written to
// the temporary file. The temporary name starts with a dot, so no listing mistakes it for a transcript.
func copyThroughTemp(src, dst string, transform func(w io.Writer, r io.Reader) (int64, error)) (read, written int64, err error) {
	temp, read, written, err := writeTemp(src, dst, transform)
	if err != nil {
		return read, written, err
	}
	if err = archiveStepFails("temp_written"); err == nil {
		err = os.Rename(temp, dst)
	}
	if err != nil {
		if archiveCrashHook == nil {
			_ = os.Remove(temp)
		}
		return read, written, err
	}
	return read, written, nil
}

// writeTemp is the first half of copyThroughTemp: it writes the transform's output to a synced temporary
// file beside dst and returns its name, leaving dst alone. It takes no lock; the caller decides when, and
// whether, to rename the file into place. A failure removes the temporary file.
func writeTemp(src, dst string, transform func(w io.Writer, r io.Reader) (int64, error)) (temp string, read, written int64, err error) {
	in, err := os.Open(src)
	if err != nil {
		return "", 0, 0, err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*.tmp")
	if err != nil {
		return "", 0, 0, err
	}
	temp = out.Name()
	counter := &countingWriter{w: out}
	read, err = transform(counter, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if archiveCrashHook == nil {
			_ = os.Remove(temp)
		}
		return "", read, counter.n, err
	}
	return temp, read, counter.n, nil
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func gzipTransform(w io.Writer, r io.Reader) (int64, error) {
	zw := gzip.NewWriter(w)
	n, err := io.Copy(zw, r)
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	return n, err
}

func gunzipTransform(w io.Writer, r io.Reader) (int64, error) {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return 0, err
	}
	defer zr.Close()
	return io.Copy(w, zr)
}

// expandedTranscript returns the path of an uncompressed copy of the compressed transcript at gzPath,
// making it when there is none or the compressed file is newer. Callers that need a seekable file with
// a size (the work-replay readers) open that copy. Older copies are removed on the way; one a reader
// still holds open stays until a later call.
func expandedTranscript(gzPath string) (string, error) {
	dir := filepath.Join(archiveRootOf(filepath.Dir(gzPath)), expandedFolder) // one folder for the whole archive, months included
	expanded := filepath.Join(dir, strings.TrimSuffix(filepath.Base(gzPath), gzSuffix))
	gzInfo, err := os.Stat(gzPath)
	if err != nil {
		return "", err
	}
	if info, statErr := os.Stat(expanded); statErr == nil && !info.ModTime().Before(gzInfo.ModTime()) {
		return expanded, nil
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create expanded transcript folder: %w", err)
	}
	pruneExpanded(dir, expanded)
	if _, _, err = copyThroughTemp(gzPath, expanded, gunzipTransform); err != nil {
		return "", fmt.Errorf("expand compressed transcript %s: %w", filepath.Base(gzPath), err)
	}
	return expanded, nil
}

func pruneExpanded(dir, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if path == keep || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if info, infoErr := entry.Info(); infoErr == nil && time.Since(info.ModTime()) > expandedKeep {
			_ = os.Remove(path)
		}
	}
}

// dropExpanded removes the expanded copy of a conversation's archived transcript, if any.
func (f *TranscriptFiles) dropExpanded(conversationID string) {
	plain, err := f.archivePath(conversationID)
	if err != nil {
		return
	}
	_ = os.Remove(filepath.Join(archiveRootOf(filepath.Dir(plain)), expandedFolder, filepath.Base(plain)))
}
