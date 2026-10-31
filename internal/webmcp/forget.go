package webmcp

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ForgetGrant removes one stored grant. An origin gormlin.json supplies is
// reported as overridden, never as removed.
func (s *Service) ForgetGrant(_ context.Context, req seam.WebMCPGrantForget) (seam.WebMCPGrantForgetReply, error) {
	if werr := checkIDs(map[string]seam.OpaqueID{"command_id": req.CommandID}); werr != nil {
		return seam.WebMCPGrantForgetReply{}, werr
	}
	if req.Origin == "" || len(req.Origin) > maxOriginBytes {
		return seam.WebMCPGrantForgetReply{}, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+"origin", "")
	}
	if n := units(req.Tool); n < 1 || n > seam.WebMCPMaxToolNameUnits {
		return seam.WebMCPGrantForgetReply{}, fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+"tool", "")
	}
	target := req.Origin + "\x00" + req.Tool

	s.forgetMu.Lock()
	defer s.forgetMu.Unlock()
	s.mu.Lock()
	prior, hit, conflict := s.lookupLocked(req.CommandID, answerForget, target)
	s.mu.Unlock()
	if hit {
		return prior.(seam.WebMCPGrantForgetReply), nil
	}
	if conflict {
		return seam.WebMCPGrantForgetReply{}, s.refuseAnswer(req.CommandID, seam.WebMCPCauseCommandConflict)
	}

	effective, werr := s.readGrants()
	if werr != nil {
		return seam.WebMCPGrantForgetReply{}, werr
	}
	overridden, werr := s.overriddenOrigins()
	if werr != nil {
		return seam.WebMCPGrantForgetReply{}, werr
	}
	removed, werr := s.removeGrant(req.Origin, req.Tool)
	if werr != nil {
		return seam.WebMCPGrantForgetReply{}, werr
	}
	if _, had := effective[req.Origin].Tools[req.Tool]; !removed && !had {
		return seam.WebMCPGrantForgetReply{}, s.refuseAnswer(req.CommandID, seam.WebMCPCauseGrantMissing)
	}
	outcome := seam.WebMCPForgetRemoved
	if overridden[req.Origin] {
		outcome = seam.WebMCPForgetOverridden
	}
	if removed {
		s.appendAudit(seam.WebMCPAudit{AuditID: seam.NewOpaqueID(), Phase: seam.WebMCPAuditGrantChanged, Origin: req.Origin,
			Tool: cleanName(req.Tool, maxAuditTool), Grant: &seam.WebMCPAuditGrant{Change: seam.WebMCPGrantChangeForget, CommandID: req.CommandID}})
	}
	reply := seam.WebMCPGrantForgetReply{Origin: req.Origin, Tool: req.Tool, CommandID: req.CommandID, Outcome: outcome}
	s.mu.Lock()
	s.recordLocked(req.CommandID, answerForget, target, reply)
	s.mu.Unlock()
	s.log.Info("webmcp.grant.forgotten", "receipt", true, "origin", req.Origin, "command_id", req.CommandID,
		"outcome", outcome, "settings_changed", removed)
	return reply, nil
}
