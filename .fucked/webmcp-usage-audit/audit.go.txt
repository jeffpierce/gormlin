package webmcp

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

const maxAuditTool = 64

// auditBase fills the identity of a call into a new audit line. It holds sizes
// and digests only, never an input, a result or a page message.
func (s *Service) auditBase(c *call) seam.WebMCPAudit {
	p := c.prepared
	return seam.WebMCPAudit{
		AuditID: c.auditID, OperationID: c.caller.OperationID, ConversationID: c.caller.ConversationID,
		ToolCallID: c.caller.ToolCallID, StandingAgentID: c.caller.StandingAgentID,
		TabID: p.tabID, ContextID: p.context.ContextID, Origin: p.origin, URLRedacted: p.url,
		Tool: cleanName(p.tool.tool.Name, maxAuditTool), ToolKind: p.tool.tool.Kind, ToolDigest: p.tool.digest,
		InputBytes: len(p.input), InputSHA256: sha256Hex(p.input),
	}
}

// appendAudit writes one line to the usage home and reports the failure.
func (s *Service) appendAudit(line seam.WebMCPAudit) error {
	err := s.cfg.Usage.Append(usagelog.Line{Kind: usagelog.KindWebMCP, At: time.Now().UTC(), WebMCP: &line})
	if err != nil {
		s.log.Error("webmcp.audit.failed", "audit_id", line.AuditID, "phase", string(line.Phase), "cause", err.Error())
		return err
	}
	s.log.Debug("webmcp.audit.appended", "audit_id", line.AuditID, "phase", string(line.Phase))
	return nil
}

// auditDispatched writes the line that must exist before the Post. Without it
// the call is refused and nothing reaches the page.
func (s *Service) auditDispatched(c *call, consent consentResult) *seam.WebMCPError {
	line := s.auditBase(c)
	line.Phase = seam.WebMCPAuditDispatched
	line.Consent = consent.audit()
	if err := s.appendAudit(line); err != nil {
		return fail(seam.CodeWebMCPAuditUnavailable, seam.WebMCPCauseUsageAppend, "")
	}
	return nil
}

// auditRefused records a call that resolved to a tool and never dispatched.
func (s *Service) auditRefused(c *call, consent *consentResult, werr *seam.WebMCPError, started time.Time) {
	line := s.auditBase(c)
	line.Phase, line.Outcome = seam.WebMCPAuditRefused, seam.WebMCPOutcomeRefused
	line.Code, line.Cause = werr.Code, werr.Cause
	line.ElapsedMS = time.Since(started).Milliseconds()
	if consent != nil {
		line.Consent = consent.audit()
	}
	s.appendAudit(line)
}

// auditSettled records how a dispatched call ended.
func (s *Service) auditSettled(c *call, consent consentResult, st settlement) {
	line := s.auditBase(c)
	line.Phase, line.Consent = seam.WebMCPAuditSettled, consent.audit()
	line.Outcome, line.ElapsedMS = st.outcome, st.elapsed.Milliseconds()
	line.ResultBytes, line.ResultSHA256 = st.resultBytes, st.resultSHA
	line.PageErrorName = st.pageErrorName
	if st.err != nil {
		line.Code, line.Cause = st.err.Code, st.err.Cause
	}
	if st.interactions.Count > 0 {
		ia := st.interactions
		line.Interactions = &ia
	}
	s.appendAudit(line)
}
