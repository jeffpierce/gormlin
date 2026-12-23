package webmcp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ListedTool is one tool of the active tab's page, with the grant consent would
// find for it now. Name, Title, Description and InputSchema are page-authored.
type ListedTool struct {
	Name        string                     `json:"name"`
	Title       string                     `json:"title,omitempty"`
	Description string                     `json:"description"`
	InputSchema json.RawMessage            `json:"input_schema"`
	Annotations seam.WebMCPToolAnnotations `json:"annotations"`
	Kind        seam.WebMCPToolKind        `json:"kind"`
	Autosubmit  bool                       `json:"autosubmit,omitempty"`
	Digest      string                     `json:"digest"`
	Grant       seam.WebMCPGrant           `json:"grant"`
}

// ListResult is the active tab's registry entry as the agent sees it.
// ExecutionContext is the context to pin with expected_context; it is absent
// when the tab has no entry.
type ListResult struct {
	TabID            string                   `json:"tab_id"`
	Origin           string                   `json:"origin,omitempty"`
	URL              string                   `json:"url"`
	RegistryState    seam.WebMCPRegistryState `json:"registry_state"`
	Cause            string                   `json:"cause,omitempty"`
	ExecutionContext *seam.BrowserReadContext `json:"execution_context,omitempty"`
	Tools            []ListedTool             `json:"tools"`
	ObservedAt       time.Time                `json:"observed_at"`
}

// List reports the active tab's tools. A tab with no polyfill reporting is a
// result with its state and cause, not an error: that is what the agent asked.
func (s *Service) List(ctx context.Context) (ListResult, error) {
	tab, ok := s.selectedTab(ctx)
	if !ok {
		return ListResult{}, fail(seam.CodeWebMCPUnavailable, seam.WebMCPCauseNoActiveTab, "")
	}
	out := ListResult{TabID: tab.TabID, Tools: []ListedTool{}}
	s.mu.Lock()
	e, found := s.entryFor(tab.Handle)
	var recs []toolRec
	frameURL := tab.URL
	if !found || e.state == seam.WebMCPRegistryNone {
		out.RegistryState = seam.WebMCPRegistryNone
		out.Origin, out.URL, out.Cause = s.noneView(tab.URL, e)
	} else {
		ctx := e.context
		out.Origin, out.URL, out.ExecutionContext = e.origin, s.redactURL(e.frameURL), &ctx
		out.RegistryState, out.Cause = e.state, e.unavailableCause()
		recs = append(recs, e.tools...)
		frameURL = e.frameURL
	}
	s.mu.Unlock()
	if err := checkPage(ctx, frameURL); err != nil {
		return ListResult{}, err
	}

	if len(recs) > 0 {
		set, werr := s.readGrants()
		if werr != nil {
			return ListResult{}, werr
		}
		for _, rec := range recs {
			out.Tools = append(out.Tools, ListedTool{Name: rec.tool.Name, Title: rec.tool.Title, Description: rec.tool.Description,
				InputSchema: rec.tool.InputSchema, Annotations: rec.tool.Annotations, Kind: rec.tool.Kind, Autosubmit: rec.tool.Autosubmit,
				Digest: rec.digest, Grant: grantState(set, out.Origin, rec.tool.Name, rec.digest)})
		}
	}
	out.ObservedAt = time.Now().UTC()
	s.log.Debug("webmcp.list", "tab_id", tab.TabID, "state", string(out.RegistryState), "tools", len(out.Tools))
	return out, nil
}
