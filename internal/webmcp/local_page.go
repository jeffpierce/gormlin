package webmcp

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// localPagesLeftOut is all sites says of local pages to an agent they are closed
// to, whatever it searched for.
const localPagesLeftOut = "Local pages are left out in Project mode and for an agent with folder rules."

// localPagesClosed reports an agent whose file reads have a limit, by Project
// mode or by folder rules: the same agents read_page checks a local page for.
func localPagesClosed(ctx context.Context) bool {
	return tools.ReadBoundaryFrom(ctx) != nil || tools.HasLocalReadRules(ctx)
}

// isLocalPage reports a file: page, as the browser tools tell one.
func isLocalPage(url string) bool {
	_, local, _ := tools.FileURLPath(url)
	return local
}

// refuseLocalPage keeps an agent with limited file reads off the tools of local
// pages, also in a folder it may read: the limits decide files, and nothing here
// ties what a page registered or answered to one. shown is the page the tab
// shows or went to; e is the entry held for the tab, nil when none is used. It
// comes before anything of the entry, so that every refusal reads the same.
func (s *Service) refuseLocalPage(ctx context.Context, shown string, e *entry) *seam.WebMCPError {
	if !localPagesClosed(ctx) {
		return nil
	}
	source := "page"
	if !isLocalPage(shown) {
		if e == nil || !isLocalPage(e.frameURL) {
			return nil
		}
		source = "registry_entry"
	}
	s.log.Info("webmcp.local_page.refused", "receipt", true, "operation_id", tools.ExecutionContextFrom(ctx).OperationID,
		"source", source, "cause", seam.WebMCPCauseLocalPage)
	return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCauseLocalPage,
		"the tools of local pages are not available in Project mode or to an agent with folder rules; read_page reads a local page it may read")
}

// matchingSites returns the newest limit records that match and how many match.
// Where local pages are closed their records are in neither.
func (s *Service) matchingSites(ctx context.Context, query string, limit int) ([]seam.PalaceMemorySummary, int, error) {
	q := seam.PalaceMemoryQuery{Database: IndexDatabase, Text: query, Limit: limit}
	if !localPagesClosed(ctx) {
		page, err := s.cfg.Palace.QueryMemories(ctx, q)
		return page.Memories, page.Total, err
	}
	var web []seam.PalaceMemorySummary
	for q.Limit = 100; ; {
		page, err := s.cfg.Palace.QueryMemories(ctx, q)
		if err != nil {
			return nil, 0, err
		}
		for _, m := range page.Memories {
			if !isLocalPage(strings.TrimPrefix(m.Subject, indexSubject)) {
				web = append(web, m)
			}
		}
		q.Offset += len(page.Memories)
		if len(page.Memories) == 0 || q.Offset >= page.Total {
			break
		}
	}
	s.log.Info("webmcp.sites.local_pages_left_out", "receipt", true, "operation_id", tools.ExecutionContextFrom(ctx).OperationID,
		"left_out", q.Offset-len(web), "matching", len(web))
	return web[:min(limit, len(web))], len(web), nil
}
