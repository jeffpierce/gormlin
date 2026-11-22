package palace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) MutateMemory(ctx context.Context, in seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	if s == nil {
		return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace memory service is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	if err := validateMemoryRequest(in); err != nil {
		return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The memory mutation is invalid.", err.Error())
	}
	if err := s.ensureWritableDatabase(ctx, in); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	writer := s.writerStamp(ctx, "MutateMemory")
	s.mu.Lock()
	wake := false
	defer func() {
		owner := s.autoIndex
		s.mu.Unlock()
		if wake && owner != nil {
			owner.wakeAuto(in.Database)
		}
	}()
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceMemoryReceipt{}, s.memoryDatabaseError(in.CommandID, in.Database, string(in.Action), in.Memory.ID, err)
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	now := time.Now().UTC()
	candidate := cloneSnapshot(engine)
	var result Memory
	contentMode := "n/a"
	var fieldModes []any // keywords/tags/foundational kept|replaced, logged with the receipt
	if in.Action == "save" {
		contentMode = "replaced"
		if in.Memory.ID == 0 {
			contentMode = "new"
		} else {
			fieldModes = keepStoredFields(&in, candidate.Memories[in.Memory.ID])
		}
		if in.Memory.ID != 0 && in.KeepContent {
			// Omitted content keeps the stored body byte-for-byte; a missing entry falls through to saveMemoryCandidate's not-found.
			contentMode = "kept"
			if current := candidate.Memories[in.Memory.ID]; current != nil {
				in.Memory.Content = current.Content
			}
		}
		result, err = saveMemoryCandidate(candidate, in.Memory, in.ExpectedUpdatedAt, now, writer)
	} else {
		result, err = deleteMemoryCandidate(candidate, in.Memory.ID, in.ExpectedUpdatedAt)
	}
	if err == nil && in.Action == "save" {
		err = s.guardAgentsWrite(writer, in.Database, engine.Memories[result.ID], result)
	}
	if err == nil && in.Action == "save" {
		err = s.guardAgentDefUnique(writer, in.Database, engine.Memories, engine.Memories[result.ID], result)
	}
	if err != nil {
		err = stampMemoryNotFound(err, in.Database, in.Memory.ID)
		var stale seam.TypedError
		if errors.As(err, &stale) {
			cause := string(stale.Code)
			if stale.UnderlyingCause.Type == causeMemoryNotFound {
				cause = causeMemoryNotFound
			}
			s.memoryDiagnostic("error", in.CommandID, in.Database, string(in.Action), in.Memory.ID, in.ExpectedUpdatedAt, "", "rejected", cause, append([]any{"content", contentMode}, fieldModes...)...)
		}
		return seam.PalaceMemoryReceipt{}, err
	}
	if in.Action == "save" {
		candidate.AutoEmbeds[result.ID] = autoEmbedJob{UpdatedAt: result.UpdatedAt.UTC().Format(time.RFC3339Nano), State: "queued", CommandID: autoEmbedCommandID(in.Database, result.ID, result.UpdatedAt.UTC().Format(time.RFC3339Nano))}
	} else {
		delete(candidate.AutoEmbeds, result.ID)
	}
	receipt := memoryMutationReceipt{CommandID: in.CommandID, Database: in.Database, Action: string(in.Action), SavedAt: now.Format(time.RFC3339Nano), Memory: detached(result), Writer: stampPtr(writer)}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	frame := journalFrame{Action: string(in.Action), Memory: detached(result), MemoryOperator: true, CommandID: in.CommandID}
	if in.Action == "save" {
		job := candidate.AutoEmbeds[result.ID]
		frame.AutoEmbed = &job
	}
	if err := s.appendMemoryJournalLocked(in.Database, engine, candidate, frame); err != nil {
		s.memoryDiagnostic("error", in.CommandID, in.Database, string(in.Action), result.ID, in.ExpectedUpdatedAt, "", "failed", err.Error())
		return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The memory change could not be persisted.", "journal_append_failed")
	}
	s.memoryDiagnostic("info", in.CommandID, in.Database, string(in.Action), result.ID, in.ExpectedUpdatedAt, result.UpdatedAt.UTC().Format(time.RFC3339Nano), "applied", "journal_persisted", append([]any{"content", contentMode, "content_bytes", len(result.Content)}, fieldModes...)...)
	s.writerDecision("memory_"+string(in.Action), in.Database, in.CommandID, writer)
	out := s.memoryReceiptWire(receipt)
	embeddingState, embeddingCause := autoEmbedReceiptState(candidate, receipt)
	out.EmbeddingState, out.EmbeddingCause = seam.PalaceEmbeddingState(embeddingState), embeddingCause
	wake = in.Action == "save"
	if wake {
		s.semanticDiagnostic("info", "palace automatic embedding admission", "action", "auto_embed_queue", "command_id", in.CommandID, "database", in.Database, "memory_id", result.ID, "updated_at", out.Memory.UpdatedAt, "outcome", "queued")
	}
	return out, nil
}

func saveMemoryCandidate(engine *snapshotData, in seam.PalaceMemory, expected string, now time.Time, writer seam.WriterStamp) (Memory, error) {
	if in.ID == 0 {
		id, allocErr := allocateMemoryID(engine)
		if allocErr != nil {
			return Memory{}, memoryError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "No memory identity is available.", "memory_id_exhausted")
		}
		memory := Memory{ID: id, CreatedAt: now, UpdatedAt: now, MemoryType: in.MemoryType, Subject: in.Subject, Content: in.Content,
			Keywords: append([]string(nil), in.Keywords...), Tags: append([]string(nil), in.Tags...), Foundational: in.Foundational, IsArchived: in.Archived,
			CreatedBy: stampPtr(writer), UpdatedBy: stampPtr(writer)}
		engine.Memories[id] = &memory
		return memory, nil
	}
	current := engine.Memories[in.ID]
	if current == nil {
		return Memory{}, memoryNotFound("", in.ID)
	}
	if expected != "" && current.UpdatedAt.UTC().Format(time.RFC3339Nano) != expected {
		return Memory{}, memoryError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory changed. Reload it before saving.", "updated_at_mismatch")
	}
	memory := detached(*current)
	// An update that leaves subject or memory_type empty keeps the stored one:
	// an agent_def is found by its subject, so blanking it would lose the agent.
	if in.Subject == "" {
		in.Subject = memory.Subject
	}
	if in.MemoryType == "" {
		in.MemoryType = memory.MemoryType
	}
	textChanged := memory.Subject != in.Subject || memory.Content != in.Content
	memory.MemoryType, memory.Subject, memory.Content = in.MemoryType, in.Subject, in.Content
	memory.Keywords, memory.Tags = append([]string(nil), in.Keywords...), append([]string(nil), in.Tags...)
	memory.Foundational, memory.IsArchived, memory.UpdatedAt = in.Foundational, in.Archived, now
	memory.UpdatedBy = stampPtr(writer) // CreatedBy is kept as stored, nil for a legacy row
	if textChanged {
		memory.Vector = nil
		memory.EmbedModel, memory.EmbedModelVersion, memory.EmbedModelDigest = "", "", ""
	}
	engine.Memories[memory.ID] = &memory
	return memory, nil
}

const maxMemoryID int64 = 1<<63 - 1

func allocateMemoryID(engine *snapshotData) (int64, error) {
	id := engine.NextID
	if id < 1 {
		id = 1
	}
	for {
		if id >= maxMemoryID {
			return 0, fmt.Errorf("palace: no memory identity is available")
		}
		if memory, ok := engine.Memories[id]; !ok || memory == nil {
			engine.NextID = id + 1
			return id, nil
		}
		id++
	}
}

func deleteMemoryCandidate(engine *snapshotData, id int64, expected string) (Memory, error) {
	current := engine.Memories[id]
	if current == nil {
		return Memory{}, memoryNotFound("", id)
	}
	if expected != "" && current.UpdatedAt.UTC().Format(time.RFC3339Nano) != expected {
		return Memory{}, memoryError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory changed. Reload it before deleting.", "updated_at_mismatch")
	}
	deleted := detached(*current)
	incident := countIncidentGraphRowsBoth(engine, id)
	var next uint64
	if incident > 0 {
		var err error
		next, err = nextGraphRevision(engine)
		if err != nil {
			return Memory{}, err
		}
	}
	deleteMemoryEdges(engine, id)
	if incident > 0 {
		engine.GraphRevision = next
	}
	delete(engine.Memories, id)
	return deleted, nil
}

func filterEdges(edges []*Edge, id int64, target bool) []*Edge {
	out := edges[:0]
	for _, edge := range edges {
		if edge == nil || (target && edge.SourceID == id) || (!target && edge.TargetID == id) {
			continue
		}
		out = append(out, edge)
	}
	return out
}

func (s *Store) memoryReceiptWire(in memoryMutationReceipt) seam.PalaceMemoryReceipt {
	return seam.PalaceMemoryReceipt{CommandID: in.CommandID, Database: in.Database, Action: seam.PalaceMemoryAction(in.Action),
		Memory: s.memoryToWire(detached(in.Memory)), SavedAt: in.SavedAt, WrittenBy: s.writtenBy(in.Writer)}
}

var _ seam.PalaceMemoryService = (*Store)(nil)
