package library

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type bookmarkRecord struct {
	ID        string    `json:"id"`
	URL       string    `json:"url"`
	Title     string    `json:"title"`
	CreatedAt time.Time `json:"created_at"`
}

func decodeBookmark(m seam.PalaceMemory) (bookmarkRecord, error) {
	var r bookmarkRecord
	if err := json.Unmarshal([]byte(m.Content), &r); err != nil {
		return r, fmt.Errorf("browser library: bookmark memory %d unreadable: %w", m.ID, err)
	}
	if r.ID == "" || r.URL == "" || r.CreatedAt.IsZero() {
		return r, fmt.Errorf("browser library: bookmark memory %d has no identity", m.ID)
	}
	return r, nil
}

// loadBookmarks returns one page of bookmarks, oldest first, and whether the
// bookmarks database holds more than the page.
func (s *Store) loadBookmarks(ctx context.Context) ([]seam.BrowserBookmark, bool, error) {
	p, err := s.palace(ctx)
	if err != nil {
		return nil, false, err
	}
	rows, truncated, err := recentPage(ctx, p, bookmarksDB)
	if err != nil {
		return nil, false, fmt.Errorf("browser library: read bookmarks: %w", err)
	}
	out := make([]seam.BrowserBookmark, 0, len(rows))
	for _, m := range rows {
		if m.MemoryType != bookmarkType {
			continue
		}
		r, err := decodeBookmark(m)
		if err != nil {
			return nil, false, err
		}
		out = append(out, seam.BrowserBookmark{ID: r.ID, URL: r.URL, Title: r.Title, CreatedAt: r.CreatedAt})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, truncated, nil
}

// findBookmark searches the whole bookmarks database, not the loaded page, so
// a bookmark outside the page is still found rather than duplicated.
func findBookmark(ctx context.Context, p Palace, url string) (m seam.PalaceMemory, r bookmarkRecord, found bool, err error) {
	page, err := p.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: bookmarksDB, Text: addressNeedle(url), Archive: "all", Limit: pageSize})
	if err != nil {
		return m, r, false, fmt.Errorf("browser bookmarks: look up address: %w", err)
	}
	for _, sum := range page.Memories {
		if sum.MemoryType != bookmarkType {
			continue
		}
		m, err = p.ReadMemory(ctx, bookmarksDB, sum.ID)
		if err != nil {
			return m, r, false, fmt.Errorf("browser bookmarks: read memory %d: %w", sum.ID, err)
		}
		if r, err = decodeBookmark(m); err != nil {
			return m, r, false, err
		}
		if r.URL == url {
			return m, r, true, nil
		}
	}
	if page.Total > len(page.Memories) {
		return m, r, false, fmt.Errorf("browser bookmarks: lookup matched %d memories, more than the %d searched", page.Total, pageSize)
	}
	return m, r, false, nil
}

func checkBookmarkURL(url string) error {
	if url == "" || len(url) > maxLookupURLBytes {
		return fmt.Errorf("browser bookmarks: address is empty or longer than %d bytes", maxLookupURLBytes)
	}
	return nil
}

// RemoveBookmark deletes the bookmark for url. A url with no bookmark is an
// error: the operator's list showed one, so a missing row means it changed.
func (s *Store) RemoveBookmark(ctx context.Context, url string) (seam.BrowserBookmark, error) {
	if err := s.usable("browser bookmarks"); err != nil {
		return seam.BrowserBookmark{}, err
	}
	if err := checkBookmarkURL(url); err != nil {
		return seam.BrowserBookmark{}, err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return seam.BrowserBookmark{}, err
	}
	ctx = writerCtx(ctx)
	s.marks.Lock()
	defer s.marks.Unlock()
	m, r, found, err := findBookmark(ctx, p, url)
	if err != nil {
		return seam.BrowserBookmark{}, err
	}
	if !found {
		return seam.BrowserBookmark{}, fmt.Errorf("browser bookmarks: no bookmark exists for that address")
	}
	if err := p.Delete(ctx, bookmarksDB, m.ID); err != nil {
		return seam.BrowserBookmark{}, fmt.Errorf("browser bookmarks: remove memory %d: %w", m.ID, err)
	}
	slog.Default().Info("browser bookmark removed", "module", "browser", "bookmark_id", r.ID, "memory_id", m.ID)
	return seam.BrowserBookmark{ID: r.ID, URL: r.URL, Title: r.Title, CreatedAt: r.CreatedAt}, nil
}

// IsBookmarked reports whether url has a bookmark anywhere in the bookmarks
// database, including bookmarks older than the loaded page. An address that
// AddBookmark refuses (empty or over the length bound) has none.
func (s *Store) IsBookmarked(ctx context.Context, url string) (bool, error) {
	if err := s.usable("browser bookmarks"); err != nil {
		return false, err
	}
	if checkBookmarkURL(url) != nil {
		return false, nil
	}
	p, err := s.palace(ctx)
	if err != nil {
		return false, err
	}
	_, _, found, err := findBookmark(ctx, p, url)
	return found, err
}

// AddBookmark keeps the bookmark for url when one exists (added is false) and
// otherwise creates it. It never removes one: removal is RemoveBookmark, which
// the operator asks for by name, so pressing bookmark on a page that is already
// bookmarked cannot delete it.
func (s *Store) AddBookmark(ctx context.Context, url, title string) (mark seam.BrowserBookmark, added bool, err error) {
	if err := s.usable("browser bookmarks"); err != nil {
		return mark, false, err
	}
	if err := checkBookmarkURL(url); err != nil {
		return mark, false, err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return mark, false, err
	}
	ctx = writerCtx(ctx)
	s.marks.Lock()
	defer s.marks.Unlock()
	m, r, found, err := findBookmark(ctx, p, url)
	if err != nil {
		return mark, false, err
	}
	if found {
		slog.Default().Info("browser bookmark kept", "module", "browser", "bookmark_id", r.ID, "memory_id", m.ID, "cause", "already_bookmarked")
		return seam.BrowserBookmark{ID: r.ID, URL: r.URL, Title: r.Title, CreatedAt: r.CreatedAt}, false, nil
	}
	title = clipBytes(title, maxTitleBytes)
	rec := bookmarkRecord{ID: string(seam.NewOpaqueID()), URL: url, Title: title, CreatedAt: time.Now().UTC()}
	content, err := json.Marshal(rec)
	if err != nil {
		return mark, false, err
	}
	subject := title
	if subject == "" {
		subject = url
	}
	saved, err := p.Set(ctx, bookmarksDB, seam.PalaceMemory{MemoryType: bookmarkType, Subject: subject, Content: string(content),
		Keywords: []string{"bookmark"}, Tags: []string{"bookmark"}})
	if err != nil {
		return mark, false, fmt.Errorf("browser bookmarks: save: %w", err)
	}
	slog.Default().Info("browser bookmark added", "module", "browser", "bookmark_id", rec.ID, "memory_id", saved.ID)
	return seam.BrowserBookmark{ID: rec.ID, URL: rec.URL, Title: rec.Title, CreatedAt: rec.CreatedAt}, true, nil
}
