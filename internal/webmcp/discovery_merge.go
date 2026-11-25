package webmcp

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const indexFindPages = 5

// ensureIndexDatabase makes sure the webmcp database exists; "already exists"
// counts as ready.
func (w *indexWriter) ensureDatabase(ctx context.Context) *seam.WebMCPError {
	w.dbMu.Lock()
	defer w.dbMu.Unlock()
	if w.dbReady {
		return nil
	}
	_, err := w.s.cfg.Palace.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "webmcp-database-create-v1", Name: IndexDatabase,
		Description: "WebMCP tool discovery index: sites and the tools they registered (page-authored, untrusted)"})
	var typed seam.TypedError
	if err != nil && !(errors.As(err, &typed) && typed.UnderlyingCause.Type == "database_exists") {
		w.s.log.Warn("webmcp.discovery.failed", "effect", "site_document_rewritten", "cause", seam.WebMCPCauseDatabaseCreate, "error", err.Error())
		return fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCauseDatabaseCreate, "")
	}
	w.dbReady = true
	return nil
}

// findMemory returns the id of the origin's memory, 0 when it has none yet.
func (w *indexWriter) findMemory(ctx context.Context, origin string) (int64, error) {
	w.mu.Lock()
	id := w.ids[origin]
	w.mu.Unlock()
	if id != 0 {
		return id, nil
	}
	subject := indexSubject + origin
	for page := 0; page < indexFindPages; page++ {
		res, err := w.s.cfg.Palace.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: IndexDatabase, Text: subject, Offset: page * 100, Limit: 100})
		if err != nil {
			return 0, err
		}
		for _, m := range res.Memories {
			if m.Subject == subject && m.MemoryType == indexMemoryType {
				w.cacheID(origin, m.ID)
				return m.ID, nil
			}
		}
		if (page+1)*100 >= res.Total {
			break
		}
	}
	return 0, nil
}

// merge reads the origin's stored document, folds this visit into it and saves
// it. The command id makes a retried create idempotent; an update's id carries
// the version it was merged from. The save lands on the stored entry as it is
// now (gormlin:189); this writer's one goroutine is the only one merging sites.
func (w *indexWriter) merge(ctx context.Context, site *pendingSite) (id int64, bytes int, command string, werr *seam.WebMCPError) {
	s := w.s
	if werr := w.ensureDatabase(ctx); werr != nil {
		return 0, 0, "", werr
	}
	id, err := w.findMemory(ctx, site.origin)
	if err != nil {
		return 0, 0, "", fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, "the index lookup failed: "+err.Error())
	}
	var old *siteDoc
	command = "webmcp-disc-" + sha256Hex([]byte(site.origin))[7:15] + "-" + site.digest[:12]
	if id != 0 {
		stored, err := s.cfg.Palace.ReadMemory(ctx, IndexDatabase, id)
		if err != nil {
			w.mu.Lock()
			delete(w.ids, site.origin)
			w.mu.Unlock()
			return 0, 0, "", fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, "the stored site could not be read: "+err.Error())
		}
		command += "-" + sha256Hex([]byte(stored.UpdatedAt))[7:15]
		if old, err = parseFramed(stored.Content); err != nil {
			s.log.Warn("webmcp.discovery.failed", "effect", "site_document_rewritten", "origin", site.origin, "memory_id", id, "cause", "stored_document_unreadable_rewritten")
			old = nil
		}
	}
	doc := mergePendingSite(old, site)
	content, dropped, err := frameDoc(doc)
	if err != nil {
		return 0, 0, "", fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, "the site document could not be built: "+err.Error())
	}
	if dropped > 0 {
		s.log.Warn("webmcp.discovery.dropped", "effect", "tools_not_indexed", "origin", site.origin, "cause", "document_over_256k_least_recent_tools_dropped", "tools_dropped", dropped)
	}
	mem := siteMemory(doc, content)
	mem.ID = id
	receipt, err := s.cfg.Palace.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: command, Database: IndexDatabase,
		Action: "save", Memory: mem})
	if err != nil {
		return 0, 0, "", fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, "the Palace refused the site write: "+err.Error())
	}
	w.cacheID(site.origin, receipt.Memory.ID)
	return receipt.Memory.ID, len(content), command, nil
}

// cacheID remembers an origin's memory id, at most maxIndexMarks origins; past
// that one is forgotten and found again by its subject on its next write.
func (w *indexWriter) cacheID(origin string, id int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, known := w.ids[origin]; !known && len(w.ids) >= maxIndexMarks {
		for old := range w.ids {
			delete(w.ids, old)
			break
		}
	}
	w.ids[origin] = id
}
