package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

var retainedHomes = [2]string{Folder, ArchiveFolder}

// retainedListing is both homes as one scan listed them. placedIn counts the
// homes that list each id, compared without case so that a name the
// filesystem treats as the same file in both homes is checked as one.
type retainedListing struct {
	homes    [2][]os.DirEntry
	placedIn map[string]int
}

func (s *Store) listRetained(ctx context.Context) (retainedListing, error) {
	out := retainedListing{placedIn: make(map[string]int)}
	for i, folder := range retainedHomes {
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
func (s *Store) visitRetained(ctx context.Context, listing retainedListing, kind string, visit func(RetainedEntry) error, counts *RetainedScanCounts) error {
	listed := make(map[string]struct{}, len(listing.placedIn))
	for i, folder := range retainedHomes {
		for _, entry := range listing.homes[i] {
			if err := ctx.Err(); err != nil {
				return err
			}
			name := entry.Name()
			if !strings.HasSuffix(name, ".json") {
				if strings.HasSuffix(strings.ToLower(name), ".json") {
					if err := visit(RetainedEntry{Archived: folder == ArchiveFolder, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is not canonical")}); err != nil {
						return err
					}
				}
				continue
			}
			id := strings.TrimSuffix(name, ".json")
			if !validID.MatchString(id) || entry.IsDir() {
				if err := visit(RetainedEntry{Archived: folder == ArchiveFolder, Problem: RetainedInvalidIdentity, Err: errors.New("retained job filename is invalid")}); err != nil {
					return err
				}
				continue
			}
			counts.Listed++
			listed[scanKey(folder, id)] = struct{}{}
			item, err := s.resolveRetained(folder, id, entry, listing.placedIn[strings.ToLower(id)] > 1, counts)
			if err != nil {
				return err
			}
			if kind == "" || item.Job.Kind == kind {
				item.Job.Body = append([]byte(nil), item.Job.Body...)
			} else {
				item.Job.Body = nil
			}
			if err = visit(item); err != nil {
				return err
			}
		}
	}
	s.mu.Lock()
	s.pruneScannedLocked(listed)
	s.mu.Unlock()
	return nil
}

// resolveRetained answers one listed entry from the envelope a scan kept when
// the file still has the identity it was read with, and otherwise reads it
// under the placement lock, exactly as an uncached scan does. An id listed in
// both homes is always checked against both.
func (s *Store) resolveRetained(folder, id string, listed os.DirEntry, bothHomes bool, counts *RetainedScanCounts) (RetainedEntry, error) {
	var info fs.FileInfo
	if !bothHomes {
		info, _ = listed.Info()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if info != nil {
		if kept, ok := s.keptScanLocked(folder, id, info); ok {
			counts.Kept++
			return kept, nil
		}
	}
	item, err := s.readRetainedEntryLocked(id, folder)
	if err != nil {
		return item, err
	}
	counts.Read++
	s.keepScanLocked(folder, id, info, &item)
	return item, nil
}
