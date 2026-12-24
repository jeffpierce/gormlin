package library

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Bookmarks and history live in the Palace databases "bookmarks" and "history",
// one memory per bookmark and one per observed visit (the earlier shape).
const (
	bookmarksDB  = "bookmarks"
	historyDB    = "history"
	bookmarkType = "bookmark"
	historyType  = "history"

	// pageSize is the declared page of every list read; it is the Palace Recent
	// cap. A database holding more is reported as truncated, never silently cut.
	pageSize = 100
	// maxLookupURLBytes bounds a bookmark address, because finding an existing
	// bookmark searches the Palace by that text (Palace text bound: 1024).
	maxLookupURLBytes = 1024
	// maxTitleBytes bounds a stored title and the memory subject.
	maxTitleBytes = 512
)

// Palace is the slice of the in-process Palace store the browser library uses.
// *palace.Store satisfies it.
type Palace interface {
	Databases(context.Context) ([]seam.PalaceDatabase, string, error)
	CreateDatabase(context.Context, seam.PalaceDatabaseCreate) (seam.PalaceDatabaseCreateReceipt, error)
	Recent(context.Context, string, int) ([]seam.PalaceMemory, error)
	Set(context.Context, string, seam.PalaceMemory) (seam.PalaceMemory, error)
	Delete(context.Context, string, int64) error
	DeleteType(context.Context, string, string) (int, error)
	ClearLegacyHistory(context.Context, string, string) error
	QueryMemories(context.Context, seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error)
	ReadMemory(context.Context, string, int64) (seam.PalaceMemory, error)
}

type palaceLink struct {
	p     Palace
	mu    sync.Mutex
	ready bool
}

// writerCtx names the browser library as the writer of its Palace memories.
func writerCtx(ctx context.Context) context.Context {
	return seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "browser_library"})
}

// palace returns the Palace with both databases present. A missing database is
// created once (as the agents seed does); an existing one is never replaced.
func (s *Store) palace(ctx context.Context) (Palace, error) {
	if s.pal == nil || s.pal.p == nil {
		return nil, fmt.Errorf("browser library: Palace unavailable")
	}
	l := s.pal
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ready {
		return l.p, nil
	}
	dbs, _, err := l.p.Databases(ctx)
	if err != nil {
		return nil, fmt.Errorf("browser library: list Palace databases: %w", err)
	}
	have := map[string]bool{}
	for _, d := range dbs {
		have[d.Name] = true
	}
	for _, d := range []struct{ name, desc string }{
		{bookmarksDB, "Browser bookmarks"}, {historyDB, "Browser history"},
	} {
		if have[d.name] {
			continue
		}
		if _, err := l.p.CreateDatabase(writerCtx(ctx), seam.PalaceDatabaseCreate{
			CommandID: "gormlin.bootstrap." + d.name + ".v1", Name: d.name, Description: d.desc}); err != nil {
			return nil, fmt.Errorf("browser library: create Palace database %q: %w", d.name, err)
		}
		slog.Default().Info("browser library Palace database created", "module", "browser", "database", d.name)
	}
	l.ready = true
	return l.p, nil
}

// recentPage reads one declared page of a database and whether more exist.
func recentPage(ctx context.Context, p Palace, db string) ([]seam.PalaceMemory, bool, error) {
	rows, err := p.Recent(ctx, db, pageSize)
	if err != nil {
		return nil, false, err
	}
	count, err := p.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: db, Archive: "all", Limit: 1})
	if err != nil {
		return nil, false, err
	}
	truncated := count.Total > len(rows)
	if truncated {
		slog.Default().Info("browser library list truncated", "module", "browser", "receipt", true, "database", db,
			"page_size", pageSize, "total", count.Total)
	}
	return rows, truncated, nil
}

// addressNeedle is the Palace search text that finds a stored record whose
// address is url. Records are JSON from encoding/json, which writes &, < and >
// as &, < and >, so the raw address is not in the stored text
// when it has any of them; the quoted JSON form is, exactly. A needle longer
// than the Palace search bound is cut to a prefix, which still occurs in the
// record; callers compare the decoded address exactly either way.
func addressNeedle(url string) string {
	quoted, _ := json.Marshal(url) // a Go string always encodes
	return clipBytes(string(quoted), maxLookupURLBytes)
}

// clipBytes cuts s to at most n bytes on a rune boundary.
func clipBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
