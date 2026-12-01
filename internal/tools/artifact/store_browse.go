package artifact

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrNotFound is returned when an artifact id has no stored record.
var ErrNotFound = errors.New("artifact not found")

// Versions returns the receipt of every stored version of one artifact,
// oldest first. It reads the one manifest and never the object bytes.
func (s *Store) Versions(id string) ([]Receipt, error) {
	row, err := s.load(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make([]Receipt, 0, len(row.Versions))
	for _, v := range row.Versions {
		v = normalizeLegacy(v)
		out = append(out, receipt(row.ID, v.Version, v))
	}
	return out, nil
}

// All returns the latest version of every artifact in every conversation,
// newest first (ties broken by id, descending). A manifest that cannot be read
// or parsed is skipped and counted in skipped, with the first cause, so one
// damaged record cannot hide the rest of the Library.
func (s *Store) All() (receipts []Receipt, skipped int, firstCause error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	receipts = make([]Receipt, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".json" || !validID(strings.TrimSuffix(name, ".json")) {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(s.Root, name))
		var row manifest
		if readErr == nil {
			readErr = json.Unmarshal(data, &row)
		}
		if readErr != nil {
			skipped++
			if firstCause == nil {
				firstCause = fmt.Errorf("%s: %w", name, readErr)
			}
			continue
		}
		if len(row.Versions) == 0 {
			continue
		}
		meta := normalizeLegacy(row.Versions[len(row.Versions)-1])
		receipts = append(receipts, receipt(row.ID, meta.Version, meta))
	}
	sort.Slice(receipts, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, receipts[i].CreatedAt)
		b, _ := time.Parse(time.RFC3339Nano, receipts[j].CreatedAt)
		if a.Equal(b) {
			return receipts[i].ID > receipts[j].ID
		}
		return a.After(b)
	})
	return receipts, skipped, firstCause
}

// ValidID reports whether id has the shape of an artifact id (32 lowercase hex).
func ValidID(id string) bool { return validID(id) }
