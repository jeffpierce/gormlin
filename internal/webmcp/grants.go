package webmcp

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// grantsSection is the settings.json section this package owns:
// {"<origin>":{"tools":{"<name>":{decision,digest,decided_at,consent_id,fields}}}}.
// gormlin.json overrides it origin by origin, whole entries at a time.
const grantsSection = "webmcpPermissions"

type grantRec struct {
	Decision  seam.WebMCPGrant  `json:"decision"`
	Digest    string            `json:"digest"`
	DecidedAt time.Time         `json:"decided_at"`
	ConsentID seam.OpaqueID     `json:"consent_id,omitempty"`
	Fields    map[string]string `json:"fields,omitempty"`
}

type originGrants struct {
	Tools map[string]grantRec `json:"tools"`
}

type grantSet map[string]originGrants

// readGrants is the effective grant set (settings.json with gormlin.json over
// it). A read failure refuses the call: nothing prompts on a guess.
func (s *Service) readGrants() (grantSet, *seam.WebMCPError) {
	set := grantSet{}
	if _, err := s.cfg.Settings.Read(grantsSection, &set); err != nil {
		s.log.Error("webmcp.grants.read_failed", "cause", err.Error())
		return nil, fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsRead, "")
	}
	if werr := s.observeGrants(set); werr != nil {
		return nil, werr
	}
	return set, nil
}

// grantState is what consent sees for a tool: no grant, a deny, an allow whose
// digest matches, or an allow the tool has changed since.
func grantState(set grantSet, origin, name, digest string) seam.WebMCPGrant {
	rec, ok := set[origin].Tools[name]
	switch {
	case !ok:
		return seam.WebMCPGrantAsk
	case rec.Decision == seam.WebMCPGrantDeny:
		return seam.WebMCPGrantDeny
	case rec.Decision == seam.WebMCPGrantAllow && rec.Digest == digest:
		return seam.WebMCPGrantAllow
	case rec.Decision == seam.WebMCPGrantAllow:
		return seam.WebMCPGrantAllowStale
	}
	return seam.WebMCPGrantAsk
}

// writeGrant stores one grant in settings.json, leaving every other origin as
// it was. It never copies a gormlin.json value into settings.json.
func (s *Service) writeGrant(origin, tool string, rec grantRec) *seam.WebMCPError {
	defer s.changed()
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	// Name any outside change before this write rebases the baseline over it.
	if _, werr := s.readGrants(); werr != nil {
		return werr
	}
	stored := grantSet{}
	if _, err := s.cfg.Settings.ReadStored(grantsSection, &stored); err != nil {
		s.log.Error("webmcp.grants.read_failed", "cause", err.Error())
		return fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsRead, "")
	}
	og, known := stored[origin]
	if !known && len(stored) >= maxGrantOrigins {
		return fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseGrantsFull, "256 sites already have stored grants; forget one first")
	}
	if _, has := og.Tools[tool]; !has && len(og.Tools) >= maxGrantsOrigin {
		return fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseGrantsFull, "64 tools of this site already have stored grants; forget one first")
	}
	if og.Tools == nil {
		og.Tools = map[string]grantRec{}
	}
	og.Tools[tool] = rec
	stored[origin] = og
	if err := s.cfg.Settings.Write(grantsSection, stored); err != nil {
		s.log.Error("webmcp.grants.write_failed", "origin", origin, "cause", err.Error())
		return fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsWrite, "")
	}
	s.rebaseGrants(grantKey{origin, tool})
	return nil
}

// removeGrant deletes one stored grant from settings.json and says whether the
// file held it.
func (s *Service) removeGrant(origin, tool string) (removed bool, werr *seam.WebMCPError) {
	defer s.changed()
	s.grantsMu.Lock()
	defer s.grantsMu.Unlock()
	if _, werr := s.readGrants(); werr != nil {
		return false, werr
	}
	stored := grantSet{}
	if _, err := s.cfg.Settings.ReadStored(grantsSection, &stored); err != nil {
		s.log.Error("webmcp.grants.read_failed", "cause", err.Error())
		return false, fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsRead, "")
	}
	og, ok := stored[origin]
	if _, has := og.Tools[tool]; !ok || !has {
		return false, nil
	}
	delete(og.Tools, tool)
	if len(og.Tools) == 0 {
		delete(stored, origin)
	} else {
		stored[origin] = og
	}
	if err := s.cfg.Settings.Write(grantsSection, stored); err != nil {
		s.log.Error("webmcp.grants.write_failed", "origin", origin, "cause", err.Error())
		return false, fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsWrite, "")
	}
	s.rebaseGrants(grantKey{origin, tool})
	return true, nil
}

// overriddenOrigins lists the origins gormlin.json supplies whole.
func (s *Service) overriddenOrigins() (map[string]bool, *seam.WebMCPError) {
	over := grantSet{}
	if _, err := s.cfg.Settings.ReadOverride(grantsSection, &over); err != nil {
		s.log.Error("webmcp.grants.read_failed", "layer", "gormlin.json", "cause", err.Error())
		return nil, fail(seam.CodeWebMCPGrantsUnavailable, seam.WebMCPCauseSettingsRead, "")
	}
	out := make(map[string]bool, len(over))
	for origin := range over {
		out[origin] = true
	}
	return out, nil
}
