package library

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RemoveHistoryURL deletes every history entry recorded for url, including
// ones older than the loaded page, and returns how many it deleted. It
// searches the Palace by the address text and deletes only memories whose
// decoded address is exactly url. A round that finds nothing ends the loop; a
// result larger than one page with no match cannot be trusted, so it fails.
func (s *Store) RemoveHistoryURL(ctx context.Context, url string) (int, error) {
	if err := s.usable("browser history"); err != nil {
		return 0, err
	}
	if url == "" || len(url) > maxLookupURLBytes {
		return 0, fmt.Errorf("browser history: address is empty or longer than %d bytes", maxLookupURLBytes)
	}
	p, err := s.palace(ctx)
	if err != nil {
		return 0, historyError("write.row", err)
	}
	ctx = writerCtx(ctx)
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	removed := 0
	for {
		page, err := p.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: historyDB, Text: addressNeedle(url), Archive: "all", Limit: pageSize})
		if err != nil {
			return removed, historyError("read.query", err)
		}
		round := 0
		for _, sum := range page.Memories {
			if sum.MemoryType != historyType {
				continue
			}
			m, err := p.ReadMemory(ctx, historyDB, sum.ID)
			if err != nil {
				return removed, historyError("read.query", err)
			}
			e, err := decodeHistory(m)
			if err != nil {
				return removed, err
			}
			if e.URL != url {
				continue
			}
			if err := p.Delete(ctx, historyDB, m.ID); err != nil {
				return removed, historyError("write.row", err)
			}
			delete(s.hist.byID, e.ID)
			round++
		}
		removed += round
		if round > 0 {
			continue
		}
		if page.Total > len(page.Memories) {
			return removed, fmt.Errorf("browser history: lookup matched %d memories, more than the %d searched", page.Total, pageSize)
		}
		slog.Default().Info("browser history address removed", "module", "browser", "removed", removed)
		return removed, nil
	}
}

// ClearHistory deletes every history entry and returns how many it deleted.
// It stops with an error if the history database holds something that is not a
// history entry, rather than looping on rows it will not delete.
func (s *Store) ClearHistory(ctx context.Context) (int, error) {
	if err := s.usable("browser history"); err != nil {
		return 0, err
	}
	p, err := s.palace(ctx)
	if err != nil {
		return 0, historyError("write.row", err)
	}
	ctx = writerCtx(ctx)
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	removed := 0
	for {
		rows, err := p.Recent(ctx, historyDB, pageSize)
		if err != nil {
			return removed, historyError("read.query", err)
		}
		if len(rows) == 0 {
			s.hist.byID = nil
			slog.Default().Info("browser history cleared", "module", "browser", "removed", removed)
			return removed, nil
		}
		round := 0
		for _, m := range rows {
			if m.MemoryType != historyType {
				continue
			}
			if err := p.Delete(ctx, historyDB, m.ID); err != nil {
				return removed, historyError("write.row", err)
			}
			round++
		}
		if round == 0 {
			return removed, fmt.Errorf("browser history: the history database holds %d memories that are not history entries", len(rows))
		}
		removed += round
	}
}
