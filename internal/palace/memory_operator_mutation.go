package palace

import (
	"context"
	"errors"
	"fmt"
	"sort"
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
	digest := memoryRequestDigest(in)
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
		s.memoryDiagnostic("error", in.CommandID, in.Database, in.Action, in.Memory.ID, "", "", "unavailable", err.Error())
		return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	receipt, found := lookupReceipt(engine.MemoryReceipts, writer, in.CommandID, func(r memoryMutationReceipt) *seam.WriterStamp { return r.Writer })
	if found == receiptLegacy {
		return seam.PalaceMemoryReceipt{}, s.legacyReceiptRefusal("memory", in.Database, in.CommandID, writer)
	}
	if found == receiptHit {
		if receipt.RequestDigest != digest || receipt.Database != in.Database || receipt.Action != in.Action {
			s.memoryDiagnostic("error", in.CommandID, in.Database, in.Action, in.Memory.ID, "", "", "conflict", "command_payload_conflict")
			return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The memory command conflicts with an existing receipt.", "command_payload_conflict")
		}
		s.memoryDiagnostic("info", in.CommandID, in.Database, in.Action, receipt.Memory.ID, "", receipt.Memory.UpdatedAt.UTC().Format(time.RFC3339Nano), "replay", "receipt_replayed")
		s.writerDecision("memory_replay", in.Database, in.CommandID, writer, receipt.Writer)
		s.memoryReceiptCensus(in.CommandID, in.Database, in.Action, "replay", len(engine.MemoryReceipts))
		out := s.memoryReceiptWire(receipt, true)
		out.EmbeddingState, out.EmbeddingCause = autoEmbedReceiptState(engine, receipt)
		wake = out.EmbeddingState == "queued"
		return out, nil
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	now := time.Now().UTC()
	candidate := cloneSnapshot(engine)
	var result Memory
	if in.Action == "save" {
		result, err = saveMemoryCandidate(candidate, in.Memory, in.ExpectedUpdatedAt, now, writer)
	} else {
		result, err = deleteMemoryCandidate(candidate, in.Memory.ID, in.ExpectedUpdatedAt)
	}
	if err != nil {
		var stale seam.TypedError
		if errors.As(err, &stale) {
			s.memoryDiagnostic("error", in.CommandID, in.Database, in.Action, in.Memory.ID, in.ExpectedUpdatedAt, "", "rejected", string(stale.Code))
		}
		return seam.PalaceMemoryReceipt{}, err
	}
	if in.Action == "save" {
		candidate.AutoEmbeds[result.ID] = autoEmbedJob{UpdatedAt: result.UpdatedAt.UTC().Format(time.RFC3339Nano), State: "queued", CommandID: autoEmbedCommandID(in.Database, result.ID, result.UpdatedAt.UTC().Format(time.RFC3339Nano))}
	} else {
		delete(candidate.AutoEmbeds, result.ID)
	}
	receipt = memoryMutationReceipt{CommandID: in.CommandID, RequestDigest: digest, Database: in.Database, Action: in.Action, SavedAt: now.Format(time.RFC3339Nano), Memory: detached(result), Writer: stampPtr(writer)}
	if candidate.MemoryReceipts == nil {
		candidate.MemoryReceipts = map[string]memoryMutationReceipt{}
	}
	receiptKey := memoryReceiptKey(receipt)
	candidate.MemoryReceipts[receiptKey] = receipt
	// contracts/catalog/command-receipt-retention.v1.md bounds the MemoryReceipts
	// family (one map, one family — ruling 42's neighbor rule for the four
	// receipt maps beside MaintenanceReceipts) inside this same cloned snapshot,
	// so eviction is persisted by the one flush below and never a separate sweep
	// or a read-path side effect. maintenanceReceiptBound/Floor are
	// maintenance_receipts.go's numbers for that one contract; retention is one
	// rule for every family and reuses them rather than restating 256/24h here.
	retention := evictMemoryReceipts(candidate.MemoryReceipts, receiptKey, now)
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceMemoryReceipt{}, err
	}
	frame := journalFrame{Action: in.Action, Memory: detached(result), MemoryOperator: true,
		Receipt: &receipt, EvictedReceipts: missingReceiptKeys(engine.MemoryReceipts, candidate.MemoryReceipts)}
	if in.Action == "save" {
		job := candidate.AutoEmbeds[result.ID]
		frame.AutoEmbed = &job
	}
	if err := s.appendMemoryJournalLocked(in.Database, engine, candidate, frame); err != nil {
		s.memoryDiagnostic("error", in.CommandID, in.Database, in.Action, result.ID, in.ExpectedUpdatedAt, "", "failed", err.Error())
		return seam.PalaceMemoryReceipt{}, memoryError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The memory change could not be persisted.", "journal_append_failed")
	}
	s.memoryDiagnostic("info", in.CommandID, in.Database, in.Action, result.ID, in.ExpectedUpdatedAt, result.UpdatedAt.UTC().Format(time.RFC3339Nano), "applied", "journal_persisted")
	s.writerDecision("memory_"+in.Action, in.Database, in.CommandID, writer, nil)
	s.memoryReceiptRetention(in.CommandID, in.Database, in.Action, retention)
	out := s.memoryReceiptWire(receipt, false)
	out.EmbeddingState, out.EmbeddingCause = autoEmbedReceiptState(candidate, receipt)
	wake = in.Action == "save"
	if wake {
		s.semanticDiagnostic("info", "palace automatic embedding admission", "action", "auto_embed_queue", "command_id", in.CommandID, "database", in.Database, "memory_id", result.ID, "updated_at", out.Memory.UpdatedAt, "outcome", "queued")
	}
	return out, nil
}

func missingReceiptKeys(before, after map[string]memoryMutationReceipt) []string {
	removed := make([]string, 0)
	for key := range before {
		if _, retained := after[key]; !retained {
			removed = append(removed, key)
		}
	}
	sort.Strings(removed)
	return removed
}

// memoryReceiptCensus records the durable command-receipt population a replay
// leaves behind. Retention only evicts on the write path — "no eviction on a
// read path" — so a replay reports the population unchanged; see
// memoryReceiptRetention for what a write records.
func (s *Store) memoryReceiptCensus(commandID, database, action, outcome string, receipts int) {
	s.semanticDiagnostic("info", "palace memory receipt census", "action", "memory_receipts",
		"command_id", commandID, "database", database, "memory_action", action,
		"outcome", outcome, "receipts", receipts)
}

// memoryReceiptRetention records what contracts/catalog/command-receipt-retention.v1.md's
// bound and floor did to the MemoryReceipts family inside the same
// clone-flush transaction that wrote the receipt: at most 256 receipts,
// nothing inside the 24-hour floor evicted, ascending SavedAt then ascending
// command id, the command in progress never eligible. A family driven past
// its bound entirely within the floor keeps every receipt and reports the
// overflow instead of forcing an eviction that would turn a lost-reply retry
// into a duplicate write (an evicted create has no prior version to replay
// against).
func (s *Store) memoryReceiptRetention(commandID, database, action string, out memoryReceiptEvictionOutcome) {
	cause, level := "receipt_recorded", "info"
	if out.overflow {
		cause, level = "receipt_family_overflow", "error"
	}
	s.semanticDiagnostic(level, "palace memory receipt retention", "action", "memory_receipts_retention",
		"command_id", commandID, "database", database, "memory_action", action, "cause", cause,
		"population_before", out.populationBefore, "population_after", out.populationAfter,
		"evicted", out.evicted, "inside_floor", out.insideFloor, "oldest_retained", out.oldestRetained,
		"bound", maintenanceReceiptBound, "overflow", out.overflow)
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
		return Memory{}, memoryError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory is unavailable or stale.", "memory_missing")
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
		return Memory{}, memoryError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory is unavailable or stale.", "memory_missing")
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

func (s *Store) memoryReceiptWire(in memoryMutationReceipt, replayed bool) seam.PalaceMemoryReceipt {
	return seam.PalaceMemoryReceipt{CommandID: in.CommandID, Database: in.Database, Action: in.Action,
		Memory: s.memoryToWire(detached(in.Memory)), SavedAt: in.SavedAt, Replayed: replayed, WrittenBy: s.writtenBy(in.Writer)}
}

var _ seam.PalaceMemoryService = (*Store)(nil)
