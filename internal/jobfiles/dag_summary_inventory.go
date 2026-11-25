package jobfiles

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// A legacy writer replaces an envelope with a newly created file, and
// archive, restore, and delete change hot membership. Size and mtime alone
// cannot identify a replacement, so the inventory includes the file ID.
// It reads the DAG kind's folders only (the folder names the kind).
func (s *Store) dagSummaryInventory() (string, error) {
	hot, err := s.files.Path(KindFolder(TrackedDAGKind))
	if err != nil {
		return "", err
	}
	files, err := dagSummaryHotFiles(hot)
	if err != nil {
		return "", fmt.Errorf("read active envelope metadata: %w", err)
	}
	names := make([]string, 0, len(files))
	active := make(map[string]bool, len(files))
	for name := range files {
		names = append(names, name)
		active[strings.ToLower(name)] = true
	}
	sort.Strings(names)
	digest := sha256.New()
	for _, name := range names {
		fmt.Fprintf(digest, "hot %q %v\n", name, files[name])
	}

	// Only a matching archive name can affect an active run's placement.
	// Archive envelopes themselves are never opened.
	for _, folder := range s.archiveHomes(TrackedDAGKind) { // the flat folder and each month folder
		archive, err := s.files.Path(folder)
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(archive)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("list archived envelope names: %w", err)
		}
		for _, entry := range entries {
			if !entry.IsDir() && active[strings.ToLower(entry.Name())] {
				fmt.Fprintf(digest, "archive %q\n", entry.Name())
			}
		}
	}
	return fmt.Sprintf("%x", digest.Sum(nil)), nil
}

func isDAGSummaryEnvelopeName(name string) bool {
	return strings.HasSuffix(strings.ToLower(name), ".json")
}
