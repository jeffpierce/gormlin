package webmcp

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	maxSitesQueryBytes = 256
	maxSitesLimit      = 20
	defaultSitesLimit  = 10
	maxSiteDescUnits   = 200
)

// SiteToolSummary is one tool of a remembered site. Every text field was
// written by a page; the tool family frames the whole result as untrusted.
type SiteToolSummary struct {
	Name        string                     `json:"name"`
	Title       string                     `json:"title,omitempty"`
	Description string                     `json:"description"`
	Kind        seam.WebMCPToolKind        `json:"kind"`
	Annotations seam.WebMCPToolAnnotations `json:"annotations"`
	Pages       []string                   `json:"pages"`
	LastSeen    string                     `json:"last_seen"`
}

// SiteSummary is one remembered origin.
type SiteSummary struct {
	Origin   string            `json:"origin"`
	LastSeen string            `json:"last_seen"`
	Tools    []SiteToolSummary `json:"tools"`
}

// SitesResult is what the discovery index knows. Unreadable counts matching
// memories that were not a valid site document. Total is absent when local
// pages may be closed to the agent: it would count those too.
type SitesResult struct {
	Sites      []SiteSummary `json:"sites"`
	Total      *int          `json:"total,omitempty"`
	Unreadable int           `json:"unreadable"`
	ObservedAt time.Time     `json:"observed_at"`
}

// Sites searches the discovery index: which sites offered a tool like this,
// whether or not any of their pages is open.
func (s *Service) Sites(ctx context.Context, query string, limit int) (SitesResult, error) {
	if len(query) > maxSitesQueryBytes {
		return SitesResult{}, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+"query", "")
	}
	if limit == 0 {
		limit = defaultSitesLimit
	}
	if limit < 1 || limit > maxSitesLimit {
		return SitesResult{}, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+"limit", "")
	}
	ctx = seam.WithWriter(ctx, seam.WriterStamp{Kind: seam.WriterKindWebMCPDiscovery})
	if werr := s.index.ensureDatabase(ctx); werr != nil {
		return SitesResult{}, werr
	}
	out := SitesResult{Sites: []SiteSummary{}, ObservedAt: time.Now().UTC()}
	limited, total := tools.ReadBoundaryFrom(ctx) != nil || tools.HasLocalReadRules(ctx), 0
	for offset := 0; ; {
		page, err := s.cfg.Palace.QueryMemories(ctx, seam.PalaceMemoryQuery{Database: IndexDatabase, Text: query, Limit: limit, Offset: offset})
		if err != nil {
			s.log.Warn("webmcp.sites.query", "cause", seam.WebMCPCausePalaceUnavailable, "error", err.Error())
			return SitesResult{}, fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, err.Error())
		}
		for _, summary := range page.Memories {
			offset++
			if summary.MemoryType != indexMemoryType {
				out.Unreadable++
				continue
			}
			memory, err := s.cfg.Palace.ReadMemory(ctx, IndexDatabase, summary.ID)
			if err != nil {
				return SitesResult{}, fail(seam.CodeWebMCPIndexUnavailable, seam.WebMCPCausePalaceUnavailable, err.Error())
			}
			doc, err := parseFramed(memory.Content)
			if err != nil {
				out.Unreadable++
				continue
			}
			if limited && closedOrigin(ctx, doc.Origin) {
				continue
			}
			if out.Sites = append(out.Sites, summarize(doc)); len(out.Sites) == limit {
				break
			}
		}
		total = page.Total
		// Another page is read only in the place of what was left out.
		if len(out.Sites)+out.Unreadable >= limit || len(page.Memories) == 0 || offset >= page.Total {
			break
		}
	}
	if !limited {
		out.Total = &total
	}
	s.log.Info("webmcp.sites.query", "receipt", true, "query_bytes", len(query), "limit", limit, "total", total,
		"returned", len(out.Sites), "unreadable", out.Unreadable)
	return out, nil
}

// closedOrigin reports a local page the agent may not read. A file's origin is
// its path (originOf).
func closedOrigin(ctx context.Context, origin string) bool {
	path, local := strings.CutPrefix(origin, "file://")
	if !local {
		return false
	}
	path, _, err := tools.FileURLPath((&url.URL{Scheme: "file", Path: path}).String())
	// The index drops a share's server; what is left is not absolute on Windows
	// and must not be taken as a path in the project.
	return err != nil || !filepath.IsAbs(path) || tools.CheckLocalRead(ctx, path) != nil
}

func summarize(doc *siteDoc) SiteSummary {
	site := SiteSummary{Origin: doc.Origin, LastSeen: doc.LastSeen, Tools: make([]SiteToolSummary, 0, len(doc.Tools))}
	for _, t := range doc.Tools {
		desc, _ := clipUnits(t.Description, maxSiteDescUnits)
		site.Tools = append(site.Tools, SiteToolSummary{Name: t.Name, Title: t.Title, Description: desc, Kind: t.Kind,
			Annotations: t.Annotations, Pages: t.Pages, LastSeen: t.LastSeen})
	}
	return site
}
