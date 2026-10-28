package library

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bookmarks and history are plain files under the data root. The plan puts
// them in the Palace "bookmarks" and "history" databases; that move is not
// made yet.
const (
	bookmarksFile = "browser/bookmarks.json"
	historyFile   = "browser/history.jsonl"
)

type bookmarkRecord struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"createdAt"`
}

func (s *Store) loadBookmarks() ([]seam.BrowserBookmark, error) {
	var recs []bookmarkRecord
	err := s.homes.Files.ReadJSON(bookmarksFile, &recs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("browser library: read bookmarks: %w", err)
	}
	out := make([]seam.BrowserBookmark, 0, len(recs))
	for _, r := range recs {
		out = append(out, seam.BrowserBookmark{ID: r.ID, URL: r.URL, Title: r.Title, CreatedAt: r.CreatedAt})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *Store) saveBookmarks(marks []seam.BrowserBookmark) error {
	seen := map[string]bool{}
	recs := make([]bookmarkRecord, 0, len(marks))
	for _, m := range marks {
		if seen[m.URL] {
			return fmt.Errorf("browser library: duplicate bookmark url")
		}
		seen[m.URL] = true
		recs = append(recs, bookmarkRecord{ID: m.ID, URL: m.URL, Title: m.Title, CreatedAt: m.CreatedAt.UTC()})
	}
	if err := s.homes.Files.WriteJSON(bookmarksFile, recs); err != nil {
		return fmt.Errorf("browser library: write bookmarks: %w", err)
	}
	return nil
}

type historyRecord struct {
	ID         string    `json:"id"`
	URL        string    `json:"url"`
	Title      string    `json:"title"`
	ObservedAt time.Time `json:"observedAt"`
}

// historyCache holds the replayed history file; it is filled on first use.
type historyCache struct {
	mu     sync.Mutex
	loaded bool
	byID   map[string]seam.BrowserHistoryEntry
}
