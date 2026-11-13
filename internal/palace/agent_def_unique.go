package palace

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// guardAgentDefUnique refuses a write that would give an agent id a second
// active agent_def. Two active agent_defs for one id make that agent
// unavailable (duplicateAgentDefs), so the write that would add the second is
// refused, whoever makes it: Admin, the Memory Bank, an agent or host code.
// Editing an entry that already is that id's active agent_def, and archiving
// one, pass. memories is the database before the write; before is nil for a
// new entry.
func (s *Store) guardAgentDefUnique(writer seam.WriterStamp, database string, memories map[int64]*Memory, before *Memory, after Memory) error {
	if database != AgentsDatabase || after.MemoryType != "agent_def" || after.IsArchived {
		return nil
	}
	if before != nil && before.MemoryType == "agent_def" && !before.IsArchived && before.Subject == after.Subject {
		return nil
	}
	for id, other := range memories {
		if other == nil || id == after.ID || other.MemoryType != "agent_def" || other.IsArchived || other.Subject != after.Subject {
			continue
		}
		if s != nil && s.log != nil {
			s.log.Info("palace agents write refused", "receipt", true, "module", "palace", "decision_point", "agent_def_unique",
				"database", database, "memory_id", after.ID, "standing_agent_id", after.Subject, "existing_agent_def_entry", other.ID,
				"writer_kind", writer.Kind, "principal", receiptPrincipal(writer), "operation_id", writer.OperationID,
				"cause", "agent_def_exists")
		}
		return lifecycleError(seam.CodeAgentProtected, "agent_def_exists", fmt.Sprintf(
			"%s already has an agent definition (agents entry #%d). Edit that agent, or archive that entry first; a second one would make the agent unavailable.",
			after.Subject, other.ID))
	}
	return nil
}
