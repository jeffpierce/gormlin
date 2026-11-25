package palace

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// The agents database holds each standing agent's role, and a role may carry a
// tool list (standingagent.ParseRoleTools). Only Prime (agent:prime:main) may
// write a tool list, create a standing agent, or repoint an agent_def at a
// different role entry; no other agent can widen its own role or mint an
// unrestricted agent (project lead, 2026-11-01). A tool face serving Prime counts
// as Prime (see roleWriterVerdict). The operator's own Memory Bank and host code
// (boot seeding) are not agents and are not refused.
//
// Every route that can change an agents entry runs this check: Set,
// MutateMemory (save), and nothing else writes memories into a live database.
// Delete and archive only remove an entry, which can't grant anything; Restore
// reconstructs into an empty directory and never touches the live store;
// ImportAnswer and maintenance repair add browser answers and fill empty
// subjects, and cannot make an entry a role because agent_def writes are
// guarded here.

// guardAgentsWrite refuses a write to the agents database that only Prime (or a
// tool face serving Prime) may make, and not Prime's delegated work either.
// before is nil for a new entry. after is the entry as it would be stored.
func (s *Store) guardAgentsWrite(writer seam.WriterStamp, database string, before *Memory, after Memory) error {
	if database != AgentsDatabase {
		return nil
	}
	verdict := roleWriterVerdictFor(writer)
	what := roleWriteChange(before, after)
	if what == "" {
		return nil
	}
	s.logRoleWrite(verdict, writer, database, after, what)
	if verdict.allowed {
		return nil
	}
	return verdict.refusal(what)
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
