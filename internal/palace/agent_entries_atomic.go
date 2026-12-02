package palace

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/standingagent"
)

// SaveAgentEntries commits an agent_def and its new text entries in one Palace
// snapshot. References are appended to definition.Content using allocated IDs.
// A new definition is insert-if-absent by subject; conversion must supply the
// revision it read. No intermediate entries become visible or durable.
func (s *Store) SaveAgentEntries(ctx context.Context, definition seam.PalaceMemory, texts map[string]string, expected string) (seam.PalaceMemory, map[string]int64, error) {
	if err := contextErr(ctx); err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	if definition.MemoryType != "agent_def" || strings.TrimSpace(definition.Subject) == "" {
		return seam.PalaceMemory{}, nil, fmt.Errorf("palace: agent bundle requires an agent_def and subject")
	}
	for key := range texts {
		if key != "soul" && key != "role" && key != "agent_instructions" {
			return seam.PalaceMemory{}, nil, fmt.Errorf("palace: unsupported agent text %q", key)
		}
	}
	writer := s.writerStamp(ctx, "SaveAgentEntries")
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(AgentsDatabase)
	if err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	if definition.ID == 0 {
		var existing *Memory
		for _, memory := range engine.Memories {
			if memory != nil && memory.MemoryType == "agent_def" && memory.Subject == definition.Subject && !memory.IsArchived {
				if existing != nil {
					return seam.PalaceMemory{}, nil, fmt.Errorf("palace: multiple active agent definitions for %q; no seed written", definition.Subject)
				}
				existing = memory
			}
		}
		if existing != nil {
			refs, err := agentBundleReferences(existing.Content)
			return s.memoryToWire(*existing), refs, err
		}
	} else if expected == "" {
		return seam.PalaceMemory{}, nil, fmt.Errorf("palace: agent conversion requires the observed updated_at")
	}
	candidate := cloneSnapshot(engine)
	// Boot conversion of an old-shape definition keeps its compare: an operator
	// edit made since the boot read is never overwritten by the migration.
	if current := candidate.Memories[definition.ID]; definition.ID != 0 && current != nil && current.UpdatedAt.UTC().Format(time.RFC3339Nano) != expected {
		return seam.PalaceMemory{}, nil, memoryError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction, "The agent definition changed after it was read for conversion; nothing was converted.", "updated_at_mismatch")
	}
	now := time.Now().UTC()
	refs := map[string]int64{}
	definition.Content = strings.TrimRight(definition.Content, "\n") + "\n"
	for _, key := range []string{"soul", "role", "agent_instructions"} {
		text := texts[key]
		if strings.TrimSpace(text) == "" {
			continue
		}
		memory, err := saveMemoryCandidate(candidate, seam.PalaceMemory{MemoryType: key,
			Subject: definition.Subject + " " + key, Content: text}, now, writer)
		if err != nil {
			return seam.PalaceMemory{}, nil, err
		}
		if err := s.guardAgentsWrite(writer, AgentsDatabase, nil, memory); err != nil {
			return seam.PalaceMemory{}, nil, err
		}
		refs[key] = memory.ID
		definition.Content += fmt.Sprintf("%s: %d\n", key, memory.ID)
	}
	// Decode before committing: malformed definitions must not leave child rows.
	if _, err := standingagent.DecodeAgentDef([]byte(definition.Content)); err != nil {
		return seam.PalaceMemory{}, nil, fmt.Errorf("palace: invalid agent definition: %w", err)
	}
	saved, err := saveMemoryCandidate(candidate, definition, now, writer)
	if err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	if err := s.guardAgentsWrite(writer, AgentsDatabase, engine.Memories[saved.ID], saved); err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	if err := s.guardAgentDefUnique(writer, AgentsDatabase, engine.Memories, engine.Memories[saved.ID], saved); err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	written := []int64{saved.ID}
	for _, key := range []string{"soul", "role", "agent_instructions"} {
		if id, ok := refs[key]; ok {
			written = append(written, id)
		}
	}
	cite, err := s.stageCitationSnapshotLocked(AgentsDatabase, engine, candidate, written, now, writer)
	if err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceMemory{}, nil, err
	}
	s.engines[AgentsDatabase] = candidate
	if err := s.checkpointLocked(AgentsDatabase, "agents"); err != nil {
		// The snapshot may already have committed before journal reset failed.
		// Reload before retry, never resurrect the old cache or allocate again
		// from it. The definition and its children share the same atomic outcome.
		delete(s.engines, AgentsDatabase)
		s.log.Error("agent entries commit needs reconciliation", "module", "palace", "operation_id", writer.OperationID,
			"standing_agent_id", definition.Subject, "effect", "reload complete bundle from disk before retry", "error", err)
		return seam.PalaceMemory{}, nil, fmt.Errorf("palace: agent bundle persistence could not be confirmed on disk: %w", err)
	}
	s.writerDecision("agent_entries_saved_atomically", AgentsDatabase, "", writer)
	s.settleCitationSnapshotLocked("agent_entries", cite, writer, now)
	return s.memoryToWire(saved), refs, nil
}

func agentBundleReferences(content string) (map[string]int64, error) {
	body, err := standingagent.DecodeAgentDef([]byte(content))
	if err != nil {
		return nil, err
	}
	refs := map[string]int64{}
	for key, value := range map[string]*int64{"soul": body.Soul, "role": body.Role, "agent_instructions": body.AgentInstructions} {
		if value != nil {
			refs[key] = *value
		}
	}
	return refs, nil
}
