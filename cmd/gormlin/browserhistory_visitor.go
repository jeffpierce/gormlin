package main

import "github.com/jeffpierce/gormlin/internal/seam"

// historyVisitor is the agent a visit observed now belongs to: the agent that
// holds the browser's input, so it is browsing on its own. A visit made while
// a person holds the input, or while ownership is changing, belongs to no
// agent. Callers read it before taking b.mu; the ownership authority has its
// own lock.
func (b *browserWiring) historyVisitor() *seam.BrowserActor {
	owner := b.ownerSnapshot()
	if owner.State != "agent" || owner.Owner == nil {
		return nil
	}
	actor := *owner.Owner
	return &actor
}

// attributeVisitLocked records the visiting agent on a new history entry. A
// secure tab's history keeps exactly what it recorded before visits were
// attributed. Caller holds b.mu.
func (b *browserWiring) attributeVisitLocked(entry *seam.BrowserHistoryEntry, tab *browserTabState, visitor *seam.BrowserActor) {
	if visitor == nil {
		return
	}
	if tab.Secure {
		b.log.Debug("browser history visit not attributed", "module", "browser", "entry_id", entry.ID,
			"tab_id", tab.ID, "reason", "secure_tab", "operation_id", visitor.OperationID)
		return
	}
	entry.StandingAgentID, entry.OperationID = visitor.StandingAgentID, visitor.OperationID
	b.log.Info("browser history visit attributed", "module", "browser", "entry_id", entry.ID, "tab_id", tab.ID,
		"standing_agent_id", visitor.StandingAgentID, "operation_id", visitor.OperationID, "reason", "agent_holds_input")
}
