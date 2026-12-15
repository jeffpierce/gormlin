package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// saveBatchBound bounds one SaveHistory call to the newest entries; older
	// ones were offered by earlier calls in the session.
	saveBatchBound = 20000
	// historyCacheCap bounds the id-to-memory cache. It holds a full save batch
	// plus one loaded page, so a batch never empties the cache mid-loop;
	// reaching it empties the cache and later saves search the Palace instead.
	historyCacheCap = saveBatchBound + pageSize
)

// historyRecord is one saved visit. The agent fields are optional and left out
// when empty, so a person's visit is saved exactly as before they existed.
type historyRecord struct {
	ID              string        `json:"id"`
	URL             string        `json:"url"`
	Title           string        `json:"title"`
	ObservedAt      time.Time     `json:"observed_at"`
	StandingAgentID seam.OpaqueID `json:"standing_agent_id,omitempty"`
	OperationID     seam.OpaqueID `json:"operation_id,omitempty"`
}

type historyRef struct {
	memoryID int64
	entry    seam.BrowserHistoryEntry
}

// historyCache maps an entry id to the Palace memory that holds it.
type historyCache struct {
	mu   sync.Mutex
	byID map[string]historyRef
}

func (c *historyCache) put(memoryID int64, e seam.BrowserHistoryEntry) {
	if len(c.byID) >= historyCacheCap {
		slog.Default().Warn("browser history cache bound reached, emptied", "effect", "history_dedupe_cache_reset", "module", "browser", "cap", historyCacheCap)
		c.byID = nil
	}
	if c.byID == nil {
		c.byID = map[string]historyRef{}
	}
	c.byID[e.ID] = historyRef{memoryID: memoryID, entry: e}
}

func decodeHistory(m seam.PalaceMemory) (seam.BrowserHistoryEntry, error) {
	var r historyRecord
	if err := json.Unmarshal([]byte(m.Content), &r); err != nil {
		return seam.BrowserHistoryEntry{}, historyError("read.row", err)
	}
	if r.ID == "" || r.URL == "" || r.ObservedAt.IsZero() {
		return seam.BrowserHistoryEntry{}, historyError("read.row", fmt.Errorf("memory %d has no observed identity", m.ID))
	}
	return seam.BrowserHistoryEntry{ID: r.ID, URL: r.URL, Title: r.Title, ObservedAt: r.ObservedAt,
		StandingAgentID: r.StandingAgentID, OperationID: r.OperationID}, nil
}

// MigrateLegacyHistory completes the one-time history wipe before Browser
// startup can load or record visits.
func (s *Store) MigrateLegacyHistory(ctx context.Context) error {
	if err := s.usable("browser history"); err != nil {
		return err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return historyError("migration.open", err)
	}
	if err := p.ClearLegacyHistory(writerCtx(ctx), historyDB, historyType); err != nil {
		return historyError("migration.clear", err)
	}
	return nil
}

// LoadHistory returns the newest page of history, oldest first, and whether the
// history database holds more than the page.
func (s *Store) LoadHistory(ctx context.Context) ([]seam.BrowserHistoryEntry, bool, error) {
	if err := s.usable("browser history"); err != nil {
		return nil, false, err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return nil, false, historyError("read.query", err)
	}
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	rows, truncated, err := recentPage(ctx, p, historyDB)
	if err != nil {
		return nil, false, historyError("read.query", err)
	}
	out := make([]seam.BrowserHistoryEntry, 0, len(rows))
	for _, m := range rows {
		if m.MemoryType != historyType {
			continue
		}
		e, err := decodeHistory(m)
		if err != nil {
			return nil, false, err
		}
		s.hist.put(m.ID, e)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, truncated, nil
}

// findHistory searches the history database for the memory holding id.
func findHistory(ctx context.Context, p Palace, id string) (historyRef, bool, error) {
	page, err := p.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: historyDB, Text: id, Archive: "all", Limit: 5})
	if err != nil {
		return historyRef{}, false, historyError("read.query", err)
	}
	for _, sum := range page.Memories {
		if sum.MemoryType != historyType {
			continue
		}
		m, err := p.ReadMemory(ctx, historyDB, sum.ID)
		if err != nil {
			return historyRef{}, false, historyError("read.query", err)
		}
		e, err := decodeHistory(m)
		if err != nil {
			return historyRef{}, false, err
		}
		if e.ID == id {
			return historyRef{memoryID: m.ID, entry: e}, true, nil
		}
	}
	return historyRef{}, false, nil
}

func historyMemory(memoryID int64, e seam.BrowserHistoryEntry) (seam.PalaceMemory, error) {
	content, err := json.Marshal(historyRecord{ID: e.ID, URL: e.URL, Title: e.Title, ObservedAt: e.ObservedAt.UTC(),
		StandingAgentID: e.StandingAgentID, OperationID: e.OperationID})
	if err != nil {
		return seam.PalaceMemory{}, err
	}
	subject := e.Title
	if subject == "" {
		subject = clipBytes(e.URL, maxTitleBytes)
	}
	return seam.PalaceMemory{ID: memoryID, MemoryType: historyType, Subject: subject, Content: string(content),
		Keywords: []string{"history"}, Tags: []string{"history"}}, nil
}

// SaveHistory never deletes entries absent from a caller's snapshot. It writes
// a memory only for a new entry or a changed title; an id seen again with a
// different url or time is an identity conflict. Every entry is attempted and
// the failures are returned together.
func (s *Store) SaveHistory(ctx context.Context, entries []seam.BrowserHistoryEntry) error {
	if err := s.usable("browser history"); err != nil {
		return err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return historyError("write.row", err)
	}
	ctx = writerCtx(ctx)
	if len(entries) > saveBatchBound {
		slog.Default().Warn("browser history save batch bound reached", "effect", "oldest_entries_in_batch_not_saved", "module", "browser",
			"offered", len(entries), "bound", saveBatchBound)
		entries = entries[len(entries)-saveBatchBound:]
	}
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	var errs []error
	for _, e := range entries {
		e.Title = clipBytes(e.Title, maxTitleBytes)
		if e.ID == "" || e.URL == "" || e.ObservedAt.IsZero() {
			errs = append(errs, fmt.Errorf("browser history: invalid observed identity"))
			continue
		}
		ref, ok := s.hist.byID[e.ID]
		if !ok {
			var ferr error
			if ref, ok, ferr = findHistory(ctx, p, e.ID); ferr != nil {
				errs = append(errs, ferr)
				continue
			}
		}
		var id int64
		if ok {
			if ref.entry.URL != e.URL || !ref.entry.ObservedAt.Equal(e.ObservedAt) {
				errs = append(errs, fmt.Errorf("browser history: observed identity conflict"))
				continue
			}
			if ref.entry.Title == e.Title {
				s.hist.put(ref.memoryID, ref.entry)
				continue
			}
			id = ref.memoryID
		}
		mem, err := historyMemory(id, e)
		if err == nil {
			mem, err = p.Set(ctx, historyDB, mem)
		}
		if err != nil {
			errs = append(errs, historyError("write.row", err))
			continue
		}
		s.hist.put(mem.ID, e)
		slog.Default().Debug("browser history entry saved", "module", "browser", "history_id", e.ID, "memory_id", mem.ID, "updated", ok)
	}
	return errors.Join(errs...)
}
