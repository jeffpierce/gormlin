package webmcp

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// State is the whole operator view: open prompts, open interactions and the
// active tab's registry entry with its stored grants.
func (s *Service) State(_ context.Context) (seam.WebMCPState, error) {
	state := seam.WebMCPState{Consents: []seam.WebMCPPendingConsent{}, Interactions: []seam.WebMCPOpenInteraction{}}
	tab, hasTab := s.cfg.Tabs.Active()

	s.mu.Lock()
	for _, pc := range s.consents {
		state.Consents = append(state.Consents, pc.view)
	}
	for _, oi := range s.opens {
		state.Interactions = append(state.Interactions, oi.view)
	}
	var active *seam.WebMCPActiveTab
	var recs []toolRec
	if hasTab {
		active, recs = s.activeLocked(tab)
	}
	s.mu.Unlock()
	sort.Slice(state.Consents, func(i, j int) bool { return state.Consents[i].CreatedAt.Before(state.Consents[j].CreatedAt) })
	sort.Slice(state.Interactions, func(i, j int) bool { return state.Interactions[i].OpenedAt.Before(state.Interactions[j].OpenedAt) })

	if active != nil {
		if werr := s.fillGrants(active, recs); werr != nil {
			return seam.WebMCPState{}, werr
		}
		state.Active = active
	}
	state.ObservedAt = time.Now().UTC()
	return state, nil
}

// activeLocked builds the active tab's view without its grants.
func (s *Service) activeLocked(tab ActiveTab) (*seam.WebMCPActiveTab, []toolRec) {
	view := &seam.WebMCPActiveTab{TabID: tab.TabID, Tools: []seam.WebMCPSiteTool{}, Grants: []seam.WebMCPGrantView{}}
	e, found := s.entryFor(tab.Handle)
	if !found || e.state == seam.WebMCPRegistryNone {
		view.RegistryState = seam.WebMCPRegistryNone
		view.Origin, view.URL, view.Cause = s.noneView(tab.URL, e)
		return view, nil
	}
	view.Origin, view.URL = e.origin, s.redactURL(e.frameURL)
	view.RegistryState, view.Cause = e.state, e.unavailableCause()
	return view, append([]toolRec(nil), e.tools...)
}

// fillGrants adds each tool's grant state and every stored grant of the origin,
// registered tool or not.
func (s *Service) fillGrants(view *seam.WebMCPActiveTab, recs []toolRec) *seam.WebMCPError {
	if view.Origin == "" {
		for _, rec := range recs {
			view.Tools = append(view.Tools, viewTool(rec, seam.WebMCPGrantAsk))
		}
		return nil
	}
	set, werr := s.readGrants()
	if werr != nil {
		return werr
	}
	overridden, werr := s.overriddenOrigins()
	if werr != nil {
		return werr
	}
	view.GrantsOverridden = overridden[view.Origin]
	for _, rec := range recs {
		view.Tools = append(view.Tools, viewTool(rec, grantState(set, view.Origin, rec.tool.Name, rec.digest)))
	}
	for name, g := range set[view.Origin].Tools {
		if len(view.Grants) >= maxGrantsOrigin {
			break
		}
		view.Grants = append(view.Grants, seam.WebMCPGrantView{Tool: name, Decision: g.Decision, Digest: g.Digest, DecidedAt: g.DecidedAt,
			HandEdited: s.grantHandEdited(view.Origin, name)})
	}
	sort.Slice(view.Grants, func(i, j int) bool { return view.Grants[i].Tool < view.Grants[j].Tool })
	return nil
}

func viewTool(rec toolRec, grant seam.WebMCPGrant) seam.WebMCPSiteTool {
	return seam.WebMCPSiteTool{Name: rec.tool.Name, Title: rec.tool.Title, Kind: rec.tool.Kind,
		Annotations: rec.tool.Annotations, Autosubmit: rec.tool.Autosubmit, Digest: rec.digest, Grant: grant}
}
