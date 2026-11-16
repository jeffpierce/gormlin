package mcpclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A list page holds at most listPageCount entries and listPageBytes of them,
// the tool catalog's page bounds, but always at least one entry: an entry is
// never dropped for its size.
const (
	listPageCount = 64
	listPageBytes = 65536
)

func listWindow[T any](items []T, offset int) (int, int, *int, error) {
	if offset < 0 {
		return 0, 0, nil, errors.New("offset must be nonnegative")
	}
	start := min(offset, len(items))
	end, bytes := start, 0
	for end < len(items) && end-start < listPageCount {
		size := entryBytes(items[end])
		if end > start && bytes+size > listPageBytes {
			break
		}
		bytes += size
		end++
	}
	if end < len(items) {
		next := end
		return start, end, &next, nil
	}
	return start, end, nil, nil
}

// acquireContent takes the server's current session for one read; a server
// that is not connected is refused with the cause, and the receipt says so.
func (m *Manager) acquireContent(rc *contentReceipt, server string) (*runtimeSession, error) {
	s, err := m.acquire(server)
	if err != nil {
		rc.finish("refused", "server_unavailable")
		return nil, err
	}
	rc.s = s
	return s, nil
}

func (rc *contentReceipt) refuse(cause string, err error) error {
	rc.finish("refused", cause)
	return err
}

// offeredList is one of a server's lists as the list actions read it.
type offeredList[T any] struct {
	action, what string
	offered      func(*serverOffers) bool
	stale        func(*serverOffers) bool
	refresh      func(*runtimeSession, context.Context) error
	snapshot     func(*serverOffers) []T
}

// read serves one page of the list. An explicit refresh that fails is an
// error; a list made stale by a change notice is refreshed first, and when
// that fails the last list is served marked stale.
func (l offeredList[T]) read(ctx context.Context, m *Manager, server string, offset int, refresh bool) (seam.MCPListPage, []T, error) {
	rc := newContentReceipt(ctx, m, server, l.action)
	s, err := m.acquireContent(rc, server)
	if err != nil {
		return seam.MCPListPage{}, nil, err
	}
	defer s.release()
	if !l.offered(s.offers) {
		return seam.MCPListPage{}, nil, rc.refuse("not_offered", seam.MCPNotOfferedError{Server: server, What: l.what})
	}
	if refresh || l.stale(s.offers) {
		if err := l.refresh(s, ctx); err != nil && refresh {
			rc.finish("failed", safeCause(err))
			return seam.MCPListPage{}, nil, fmt.Errorf("the %s list of the MCP server %q could not be read: %s", l.what, server, safeCause(err))
		}
	}
	s.offers.mu.Lock()
	items := append(make([]T, 0), l.snapshot(s.offers)...)
	s.offers.mu.Unlock()
	stale := l.stale(s.offers)
	start, end, next, err := listWindow(items, offset)
	if err != nil {
		return seam.MCPListPage{}, nil, rc.refuse("bad_offset", err)
	}
	rc.finish("served", "", "count", len(items), "offset", offset, "returned_count", end-start, "stale", stale)
	page := seam.MCPListPage{Server: server, Generation: s.generation, Count: len(items), Offset: offset,
		ReturnedCount: end - start, NextOffset: next, Stale: stale}
	return page, items[start:end], nil
}

var promptList = offeredList[seam.MCPPrompt]{action: "list_prompts", what: "prompts",
	offered:  func(o *serverOffers) bool { return o.prompts != nil },
	stale:    (*serverOffers).promptsStale,
	refresh:  (*runtimeSession).refreshPrompts,
	snapshot: func(o *serverOffers) []seam.MCPPrompt { return append([]seam.MCPPrompt(nil), o.promptList...) }}

var resourceList = offeredList[seam.MCPResource]{action: "list_resources", what: "resources",
	offered:  func(o *serverOffers) bool { return o.resources != nil },
	stale:    (*serverOffers).resourcesStale,
	refresh:  (*runtimeSession).refreshResources,
	snapshot: func(o *serverOffers) []seam.MCPResource { return append([]seam.MCPResource(nil), o.resourceList...) }}

var templateList = offeredList[seam.MCPResourceTemplate]{action: "list_resource_templates", what: "resources",
	offered: func(o *serverOffers) bool { return o.resources != nil },
	stale:   (*serverOffers).resourcesStale,
	refresh: (*runtimeSession).refreshResources,
	snapshot: func(o *serverOffers) []seam.MCPResourceTemplate {
		return append([]seam.MCPResourceTemplate(nil), o.templateList...)
	}}

func (m *Manager) Prompts(ctx context.Context, server string, offset int, refresh bool) (seam.MCPPromptPage, error) {
	page, items, err := promptList.read(ctx, m, server, offset, refresh)
	return seam.MCPPromptPage{MCPListPage: page, Prompts: items}, err
}

func (m *Manager) Resources(ctx context.Context, server string, offset int, refresh bool) (seam.MCPResourcePage, error) {
	page, items, err := resourceList.read(ctx, m, server, offset, refresh)
	return seam.MCPResourcePage{MCPListPage: page, Resources: items}, err
}

func (m *Manager) ResourceTemplates(ctx context.Context, server string, offset int, refresh bool) (seam.MCPResourceTemplatePage, error) {
	page, items, err := templateList.read(ctx, m, server, offset, refresh)
	return seam.MCPResourceTemplatePage{MCPListPage: page, Templates: items}, err
}
