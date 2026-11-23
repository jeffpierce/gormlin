package palace

import (
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// The agents database holds each standing agent's role, and a role may carry a
// tool list (standingagent.ParseRoleTools). Only Prime (agent:prime:main) may
// write a tool list, create a standing agent, or repoint an agent_def at a
// different role entry; no other agent can widen its own role or mint an
// unrestricted agent (project lead, 2026-11-01). A tool face serving Prime counts
// as Prime (see roleWriterAllowed). The operator's own Memory Bank and host code
// (boot seeding) are not agents and are not refused.
//
// Every route that can change an agents entry runs this check: Set,
// MutateMemory (save), and nothing else writes memories into a live database.
// Delete and archive only remove an entry, which can't grant anything; Restore
// reconstructs into an empty directory and never touches the live store;
// ImportAnswer and maintenance repair add browser answers and fill empty
// subjects, and cannot make an entry a role because agent_def writes are
// guarded here.

// roleWriterAllowed reports whether the writer may change role-defining state.
// A tool face qualifies only when it serves the Prime role: its stamp carries
// the face's configured role in FaceRole, and the operator who configured the
// face and enabled its tool family chose to let Prime's tools be called from
// outside (project lead, gormlin:158, 2026-11-22; before that a face never
// qualified). A face serving any other role is refused. Its principal stays
// face:<id>, so receipts and labels still say it was a face.
func roleWriterAllowed(writer seam.WriterStamp) bool {
	if writer.Kind == seam.WriterKindToolFace {
		return writer.FaceRole == string(seam.StandingAgentID)
	}
	if writer.Principal == string(seam.StandingAgentID) {
		return true
	}
	if writer.Principal != "" {
		return false
	}
	return writer.Kind == seam.WriterKindMemoryBankGUI || writer.Kind == seam.WriterKindHostAPI
}

// guardAgentsWrite refuses a write to the agents database that only Prime (or a
// tool face serving Prime) may make. before is nil for a new entry. after is the entry as it would be stored.
func (s *Store) guardAgentsWrite(writer seam.WriterStamp, database string, before *Memory, after Memory) error {
	if database != AgentsDatabase {
		return nil
	}
	allowed := roleWriterAllowed(writer)
	what := roleWriteChange(before, after)
	if what == "" {
		return nil
	}
	if allowed {
		if writer.Kind == seam.WriterKindToolFace && s != nil && s.log != nil {
			s.log.Info("palace agents write allowed for tool face", "receipt", true, "module", "palace", "decision_point", "role_write_guard",
				"database", database, "memory_id", after.ID, "memory_type", after.MemoryType, "change", what,
				"face_id", strings.TrimPrefix(writer.Principal, "face:"), "face_role", writer.FaceRole, "operation_id", writer.OperationID,
				"decision", "allowed", "cause", "face_serves_prime")
		}
		return nil
	}
	if s != nil && s.log != nil {
		s.log.Info("palace agents write refused", "receipt", true, "module", "palace", "decision_point", "role_write_guard",
			"database", database, "memory_id", after.ID, "memory_type", after.MemoryType, "change", what,
			"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "face_role", writer.FaceRole, "operation_id", writer.OperationID,
			"cause", "only_prime_may_write_roles")
	}
	return seam.TypedError{Code: seam.CodeRoleWriteDenied, Phase: seam.PhaseValidation, Retryability: seam.RetryNever,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction,
		Message: fmt.Sprintf("%s: only Prime (%s) can %s. This write was refused; ask Prime to make the change.",
			seam.CodeRoleWriteDenied, seam.StandingAgentID, what),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: "only_prime_may_write_roles", Message: what}}
}

// roleWriteChange names the Prime-only change a write makes, or "" if none.
func roleWriteChange(before *Memory, after Memory) string {
	beforeContent, beforeType, beforeSubject := "", "", ""
	if before != nil {
		beforeContent, beforeType, beforeSubject = before.Content, before.MemoryType, before.Subject
	}
	if after.MemoryType == "agent_def" {
		switch {
		case beforeType != "agent_def":
			return "create a standing agent (agent_def)"
		case beforeSubject != after.Subject:
			return "rename a standing agent (agent_def subject)"
		case agentDefRole(beforeContent) != agentDefRole(after.Content):
			return "point an agent at a different role entry"
		}
	}
	if standingagent.RoleToolsChanged(beforeContent, after.Content) {
		return "change a role's tool list"
	}
	return ""
}

// agentDefRole is the role entry number an agent_def names, 0 for none or for
// a body that does not decode (an undecodable agent_def is unavailable anyway).
func agentDefRole(content string) int64 {
	body, err := standingagent.DecodeAgentDef([]byte(content))
	if err != nil || body.Role == nil {
		return 0
	}
	return *body.Role
}
