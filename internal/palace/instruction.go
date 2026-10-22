package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxInstructionBytes    = 65536
	maxInstructionSubject  = 1024
	maxInstructionDatabase = 256
	maxInstructionRevision = 128
)

type instructionHashInput struct {
	Database        string `json:"database"`
	MemoryID        int64  `json:"memory_id"`
	SourceUpdatedAt string `json:"source_updated_at"`
	Subject         string `json:"subject"`
	Content         string `json:"content"`
}

func instructionDigest(database string, memoryID int64, updatedAt, subject, content string) string {
	raw, _ := json.Marshal(instructionHashInput{Database: database, MemoryID: memoryID, SourceUpdatedAt: updatedAt, Subject: subject, Content: content})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func instructionRefValid(ref seam.PalaceInstructionRef) bool {
	if ref.Database == "" || len(ref.Database) > maxInstructionDatabase || !validName(ref.Database) || ref.MemoryID < 1 || len(ref.Digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(ref.Digest)
	return err == nil && ref.Digest == strings.ToLower(ref.Digest)
}

func captureValid(in seam.PalaceInstructionCapture) bool {
	return in.Database != "" && len(in.Database) <= maxInstructionDatabase && validName(in.Database) && in.MemoryID > 0 && in.ExpectedUpdatedAt != "" && len(in.ExpectedUpdatedAt) <= maxInstructionRevision && utf8.ValidString(in.ExpectedUpdatedAt)
}

func instructionMessage(outcome string) string {
	switch outcome {
	case "invalid_capture":
		return "Palace instruction capture request is invalid."
	case "invalid_reference":
		return "Palace instruction reference is invalid."
	case "database_not_found", "snapshot_unavailable", "store_unavailable":
		return "The named Palace database is unavailable."
	case "memory_missing", "instruction_missing":
		return "The selected Palace instruction revision is unavailable."
	case "memory_archived":
		return "The selected Palace memory is archived."
	case "stale_preview":
		return "The selected Palace memory revision is stale."
	case "memory_content_invalid":
		return "The selected Palace memory content is invalid."
	case "snapshot_corrupt":
		return "The captured Palace instruction is corrupt."
	case "snapshot_conflict":
		return "The captured Palace instruction conflicts with an existing revision."
	case "snapshot_save_failed":
		return "The Palace instruction snapshot could not be saved."
	default:
		return "Palace instruction operation was not completed."
	}
}

func (s *Store) instructionFailure(code seam.Code, phase seam.Phase, retry seam.Retryability, database string, memoryID int64, digest, outcome, cause string) error {
	if s != nil && s.log != nil {
		s.log.Warn("palace instruction operation", "module", "palace", "database", database, "memory_id", memoryID, "digest", digest, "outcome", outcome, "cause", cause)
	}
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationOperatorAttention, Message: instructionMessage(outcome), UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: outcome, Message: cause}}
}

func (s *Store) instructionSuccess(database string, memoryID int64, digest, outcome, cause string) {
	if s != nil && s.log != nil {
		s.log.Info("palace instruction operation", "module", "palace", "database", database, "memory_id", memoryID, "digest", digest, "outcome", outcome, "cause", cause)
	}
}

func instructionRefFrom(item instructionSnapshot) seam.PalaceInstructionRef {
	return seam.PalaceInstructionRef{Database: item.Database, MemoryID: item.MemoryID, Digest: item.Digest}
}

func instructionWire(item instructionSnapshot) seam.PalaceInstructionSnapshot {
	return seam.PalaceInstructionSnapshot{Reference: instructionRefFrom(item), SourceUpdatedAt: item.SourceUpdatedAt, Subject: item.Subject, Content: item.Content}
}

func cloneInstructions(in map[string]instructionSnapshot) map[string]instructionSnapshot {
	out := make(map[string]instructionSnapshot, len(in)+1)
	for digest, item := range in {
		out[digest] = item
	}
	return out
}

func validInstruction(item instructionSnapshot) bool {
	return instructionRefValid(instructionRefFrom(item)) && item.SourceUpdatedAt != "" && utf8.ValidString(item.SourceUpdatedAt) && utf8.ValidString(item.Subject) && utf8.ValidString(item.Content) && len([]byte(item.Subject)) <= maxInstructionSubject && len([]byte(item.Content)) <= maxInstructionBytes && instructionDigest(item.Database, item.MemoryID, item.SourceUpdatedAt, item.Subject, item.Content) == item.Digest
}

func (s *Store) instructionEngineLocked(database string) (*snapshotData, error) {
	return s.readExistingEngineLocked(database)
}

func (s *Store) CaptureInstruction(ctx context.Context, in seam.PalaceInstructionCapture) (seam.PalaceInstructionSnapshot, error) {
	if err := contextErr(ctx); err != nil {
		return seam.PalaceInstructionSnapshot{}, err
	}
	if !captureValid(in) {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, in.Database, in.MemoryID, "", "invalid_capture", "capture fields are invalid")
	}
	if s == nil || s.catalog == nil {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, in.Database, in.MemoryID, "", "store_unavailable", "Palace store is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := contextErr(ctx); err != nil {
		return seam.PalaceInstructionSnapshot{}, err
	}
	if _, ok := s.catalog[in.Database]; !ok {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, in.Database, in.MemoryID, "", "database_not_found", "named database is unavailable")
	}
	engine, err := s.instructionEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryReconcileFirst, in.Database, in.MemoryID, "", "snapshot_unavailable", "native snapshot could not be read")
	}
	memory := engine.Memories[in.MemoryID]
	if memory == nil {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, in.Database, in.MemoryID, "", "memory_missing", "selected memory is unavailable")
	}
	if memory.IsArchived {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, in.Database, in.MemoryID, "", "memory_archived", "selected memory is archived")
	}
	updated := memory.UpdatedAt.UTC().Format(time.RFC3339Nano)
	if updated != in.ExpectedUpdatedAt {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, in.Database, in.MemoryID, "", "stale_preview", "selected memory revision changed")
	}
	if !utf8.ValidString(memory.Subject) || len([]byte(memory.Subject)) > maxInstructionSubject || !utf8.ValidString(memory.Content) || len([]byte(memory.Content)) > maxInstructionBytes {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, in.Database, in.MemoryID, "", "memory_content_invalid", "selected memory content is invalid")
	}
	digest := instructionDigest(in.Database, in.MemoryID, updated, memory.Subject, memory.Content)
	snapshots := engine.InstructionSnapshots
	if snapshots == nil {
		snapshots = map[string]instructionSnapshot{}
	}
	if item, ok := snapshots[digest]; ok {
		if item.Digest == digest && validInstruction(item) {
			s.instructionSuccess(in.Database, in.MemoryID, digest, "capture_replay", "immutable snapshot already present")
			return instructionWire(item), nil
		}
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeProtocolUnqualified, seam.PhaseReconciliation, seam.RetryNever, in.Database, in.MemoryID, digest, "snapshot_corrupt", "captured instruction hash does not verify")
	}
	for _, item := range snapshots {
		if item.Database == in.Database && item.MemoryID == in.MemoryID && item.SourceUpdatedAt == updated && item.Digest != digest {
			return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, in.Database, in.MemoryID, digest, "snapshot_conflict", "source revision has conflicting captured content")
		}
	}
	item := instructionSnapshot{Database: in.Database, MemoryID: in.MemoryID, SourceUpdatedAt: updated, Subject: memory.Subject, Content: memory.Content, Digest: digest}
	candidate := cloneSnapshot(engine)
	candidate.InstructionSnapshots = cloneInstructions(snapshots)
	candidate.InstructionSnapshots[digest] = item
	s.engines[in.Database] = candidate
	if err := s.saveSnapshotLocked(in.Database); err != nil {
		s.engines[in.Database] = engine
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, in.Database, in.MemoryID, digest, "snapshot_save_failed", "native snapshot save failed")
	}
	s.instructionSuccess(in.Database, in.MemoryID, digest, "capture_saved", "immutable snapshot persisted")
	return instructionWire(item), nil
}

func (s *Store) ResolveInstruction(ctx context.Context, ref seam.PalaceInstructionRef) (seam.PalaceInstructionSnapshot, error) {
	if err := contextErr(ctx); err != nil {
		return seam.PalaceInstructionSnapshot{}, err
	}
	if !instructionRefValid(ref) {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, ref.Database, ref.MemoryID, ref.Digest, "invalid_reference", "instruction reference is invalid")
	}
	if s == nil || s.catalog == nil {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, ref.Database, ref.MemoryID, ref.Digest, "store_unavailable", "Palace store is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.catalog[ref.Database]; !ok {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, ref.Database, ref.MemoryID, ref.Digest, "database_not_found", "named database is unavailable")
	}
	engine, err := s.instructionEngineLocked(ref.Database)
	if err != nil {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryReconcileFirst, ref.Database, ref.MemoryID, ref.Digest, "snapshot_unavailable", "native snapshot could not be read")
	}
	item, ok := engine.InstructionSnapshots[ref.Digest]
	if !ok || item.Digest != ref.Digest || item.Database != ref.Database || item.MemoryID != ref.MemoryID || !validInstruction(item) {
		return seam.PalaceInstructionSnapshot{}, s.instructionFailure(seam.CodeRouteUnavailable, seam.PhaseReconciliation, seam.RetryExplicitPolicyOnly, ref.Database, ref.MemoryID, ref.Digest, "instruction_missing", "captured instruction revision is unavailable")
	}
	s.instructionSuccess(ref.Database, ref.MemoryID, ref.Digest, "resolve", "captured snapshot verified")
	return instructionWire(item), nil
}

var _ seam.PalaceInstructionStore = (*Store)(nil)
