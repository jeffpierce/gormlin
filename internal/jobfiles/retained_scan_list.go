package jobfiles

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// retainedListing is the folders one scan listed (each kind's active folder and archive folders) and their entries.
// placedIn counts the folders that list each id, compared without case so that a name the filesystem treats as
// the same file in both homes is checked as one.
type retainedListing struct {
	folders  []string
	homes    [][]os.DirEntry
	placedIn map[string]int
}

// listRetained lists kind's folders, or every kind's when kind is "".
func (s *Store) listRetained(ctx context.Context, kind string) (retainedListing, error) {
	out := retainedListing{placedIn: make(map[string]int)}
	kinds := []string{kind}
	if kind == "" {
		var err error
		if kinds, err = s.knownKinds(true); err != nil {
			return out, err
		}
	} else if checkKind(kind) != nil {
		return out, nil // a kind that names no folder has no jobs
	}
	for _, k := range kinds {
		out.folders = append(out.folders, s.kindHomes(k)...)
	}
	out.homes = make([][]os.DirEntry, len(out.folders))
	for i, folder := range out.folders {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		name, err := s.files.Path(folder)
		if err != nil {
			return out, err
		}
		dir, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return out, fmt.Errorf("open retained jobs inventory: %w", err)
		}
		entries, err := dir.ReadDir(-1)
		closeErr := dir.Close()
		if err != nil {
			return out, fmt.Errorf("read retained jobs inventory: %w", err)
		}
		if closeErr != nil {
			return out, fmt.Errorf("read retained jobs inventory: %w", closeErr)
		}
		out.homes[i] = entries
		for _, entry := range entries {
			if id, ok := strings.CutSuffix(entry.Name(), ".json"); ok && validID.MatchString(id) && !entry.IsDir() {
				out.placedIn[strings.ToLower(id)]++
			}
		}
	}
	return out, nil
}

// visitRetained visits every listed entry in listing order, home by home.
func (s *Store) visitRetained(ctx context.Context, listing retainedListing, kind string, withArchive bool, visit func(RetainedEntry) error, counts *RetainedScanCounts) error {
	listed := make(map[string]struct{}, len(listing.placedIn))
	for i, folder := range listing.folders {
		archived := homeArchived(folder)
		for _, entry := range listing.homes[i] {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			if !withArchive && archived {
				// Named, not opened: what other scans kept of it stays kept.
				if id, ok := strings.CutSuffix(name, ".json"); ok && validID.MatchString(id) && !entry.IsDir() {
					counts.ArchivedSkipped++
					listed[scanKey(folder, id)] = struct{}{}
				}
				continue
			}
			if !strings.HasSuffix(name, ".json") {
				if strings.HasSuffix(strings.ToLower(name), ".json") {
					if err := visit(RetainedEntry{Archived: archived, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is not canonical")}); err != nil {
						return err
					}
				}
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			if !validID.MatchString(id) || entry.IsDir() {
				if err := visit(RetainedEntry{Archived: archived, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is invalid")}); err != nil {
					return err
				}
				continue
			}
			counts.Listed++
			listed[scanKey(folder, id)] = struct{}{}
			item, ok := s.resolveRetained(folder, id, entry, listing.placedIn[strings.ToLower(id)] > 1, kind, withArchive, counts)
			if !ok {
				continue
			}
			if kind == "" || item.Job.Kind == kind {
				item.Job.Body = append([]byte(nil), item.Job.Body...)
			} else {
				item.Job.Body = nil
			}
			if err := visit(item); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	s.pruneScannedLocked(listed, listing.folders)
	s.mu.Unlock()
	return nil
}

// resolveRetained answers one listed entry: from the envelope a scan kept when
// the file still has the identity it was read with, and otherwise by reading
// the file. The store lock is held only for the kept-entry check and the scan
// sequence number; the file is opened and read outside it (readRawEnvelope
// shares delete access, so a writer can still rename over it and the reader sees
// one whole version). A file written after `since` is noted in scanChanged and is
// not kept. A file of another kind than the scan asked for is read only for its
// envelope fields (the first few KB), however large its body is. ok is false
// when the file is gone from both homes. A scan that does not read the archive (withArchive false) leaves a file that
// moved into the archive after it was listed unopened and counts it in counts.ArchivedSkipped.
func (s *Store) resolveRetained(folder, id string, listed os.DirEntry, bothHomes bool, kind string, withArchive bool, counts *RetainedScanCounts) (item RetainedEntry, ok bool) {
	var info fs.FileInfo
	if !bothHomes {
		info, _ = listed.Info()
	}
	heldFrom := time.Now()
	s.mu.Lock()
	if info != nil {
		if kept, found := s.keptScanLocked(folder, id, info, kind); found {
			s.mu.Unlock()
			counts.Kept++
			counts.LockHeld += time.Since(heldFrom)
			return kept, true
		}
	}
	since := s.scanSeq
	s.mu.Unlock()
	counts.LockHeld += time.Since(heldFrom)
	raw := s.readRawEnvelope(folder, id, bothHomes, kind, false)
	if raw.gone && !bothHomes {
		// Moved between homes since the listing (archived, restored, or filed into its month): read it where it is now.
		other, _ := s.uniqueInKind(id, ".json", homeKind(folder))
		if other != "" && other != folder && homeArchived(other) && !withArchive {
			// It moved into the archive since the listing; this scan never opens archived envelopes.
			counts.ArchivedSkipped++
			return RetainedEntry{ID: id}, false
		}
		if other != "" && other != folder {
			if moved := s.readRawEnvelope(other, id, false, kind, false); !moved.gone {
				raw, folder, info = moved, other, nil // the listing's identity belongs to the other home
				counts.Moved++
			}
		}
	}
	if raw.gone {
		counts.Gone++
		return RetainedEntry{ID: id, Archived: homeArchived(folder)}, false
	}
	counts.Read++
	item = raw.decode(folder, id)
	heldFrom = time.Now()
	s.mu.Lock()
	if s.scanChanged[id] <= since && !s.keepScanLocked(folder, id, info, &item) { // not changed since the bytes were read
		counts.NotKept++
	}
	s.mu.Unlock()
	counts.LockHeld += time.Since(heldFrom)
	return item, true
}

// headerRead is how much of a file is read first to learn its envelope fields.
const headerRead = 16 << 10

// ErrHeaderUnrecognized is why a strict read stopped: the file is larger than the header read and its first bytes
// do not hold this job's id, kind and state, so it was not read whole.
var ErrHeaderUnrecognized = errors.New("the file does not start with a job envelope header")

// rawEnvelope is what was read of one file under the lock, before it is decoded.
type rawEnvelope struct {
	data       []byte // the whole file; empty when header is set
	header     Job    // the envelope fields, when the file is not of the kind asked for
	headerOnly bool
	both, gone bool
	err        error // the file could not be opened or read
}

// strictHeader refuses, instead of reading it whole, a file larger than the header read whose first bytes are not a job
// envelope header: a caller that reads files it has no reason to trust (the archive) must not pay for the whole of one.
// It takes no lock. The file is opened sharing delete (openExactEnvelope), so a concurrent move is not refused and a
// replace is never seen half-done; on Windows a replace-rename over the file IS refused while this handle is open,
// and the writer retries it for a bounded time (filestore replaceRetry), so the read delays that write, never fails it.
func (s *Store) readRawEnvelope(folder, id string, bothHomes bool, kind string, strictHeader bool) (raw rawEnvelope) {
	if bothHomes {
		return rawEnvelope{both: true}
	}
	abs, err := s.files.Path(folder + "/" + id + ".json")
	if err != nil {
		return rawEnvelope{err: err}
	}
	file, err := openExactEnvelope(abs)
	if errors.Is(err, os.ErrNotExist) {
		return rawEnvelope{gone: true}
	}
	if err != nil {
		return rawEnvelope{err: err}
	}
	defer file.Close()
	var prefix []byte
	if kind != "" {
		prefix = make([]byte, headerRead)
		n, readErr := io.ReadFull(file, prefix)
		prefix = prefix[:n]
		if readErr == nil { // more follows: the file is larger than the prefix
			header, hErr := readEnvelopeHeader(bytes.NewReader(prefix))
			known := hErr == nil && header.ID == id && header.State != "" && header.Kind != ""
			switch {
			case known && header.Kind != kind:
				return rawEnvelope{header: header, headerOnly: true}
			case !known && strictHeader:
				return rawEnvelope{err: fmt.Errorf("%s/%s.json: %w", folder, id, ErrHeaderUnrecognized)}
			}
		} else if readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return rawEnvelope{err: readErr}
		}
	}
	rest, err := io.ReadAll(io.LimitReader(file, int64(filestore.FileBound())+1-int64(len(prefix))))
	if err != nil {
		return rawEnvelope{err: err}
	}
	data := append(prefix, rest...)
	if len(data) > filestore.FileBound() {
		return rawEnvelope{err: fmt.Errorf("%s/%s.json is over the %d-byte file bound", folder, id, filestore.FileBound())}
	}
	return rawEnvelope{data: data}
}

// decode turns what was read into the entry a scan reports, without any lock.
func (r rawEnvelope) decode(folder, id string) RetainedEntry {
	item := RetainedEntry{ID: id, Archived: homeArchived(folder)}
	switch {
	case r.both:
		item.Problem, item.Err = RetainedAmbiguous, errors.New("retained job exists in both homes")
	case r.err != nil:
		item.Problem, item.Err = RetainedUnreadable, fmt.Errorf("retained job cannot be read: %w", r.err)
	case r.headerOnly:
		item.Job, item.headerOnly = r.header, true
	default:
		if err := json.Unmarshal(r.data, &item.Job); err != nil {
			item.Job, item.Problem, item.Err = Job{}, RetainedUnreadable, fmt.Errorf("retained job cannot be read: decode %s/%s.json: %w", folder, id, err)
		} else if item.Job.ID != id || item.Job.Kind == "" || item.Job.State == "" {
			item.Job, item.Problem, item.Err = Job{}, RetainedInvalidEnvelope, errors.New("retained job envelope has invalid identity or state")
		}
	}
	return item
}
