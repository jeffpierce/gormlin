package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EmbedMemory embeds one frozen record revision. The network call is made
// without the Store lock; the second read is the CAS boundary for persistence.
func (s *Store) EmbedMemory(ctx context.Context, in seam.PalaceEmbedRequest) (seam.PalaceEmbedReceipt, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The Palace semantic service is unavailable.", "store_unavailable")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceEmbedReceipt{}, err
	}
	if err := validSemanticEmbed(in); err != nil {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeProtocolUnqualified, seam.PhaseValidation, seam.RetryNever, "The semantic embed request is invalid.", err.Error())
	}
	digest := semanticEmbedDigest(in)
	writer := s.writerStamp(ctx, "EmbedMemory")

	s.mu.Lock()
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if receipt, ok, refusal := s.embedReceipt(engine, writer, in); refusal != nil {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, refusal
	} else if ok {
		s.mu.Unlock()
		if receipt.RequestDigest != digest || receipt.Database != in.Database || receipt.MemoryID != in.MemoryID || receipt.SourceUpdatedAt != in.ExpectedUpdatedAt {
			s.semanticDiagnostic("error", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "outcome", "conflict", "cause", "command_payload_conflict")
			return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The semantic embed command conflicts with an existing receipt.", "command_payload_conflict")
		}
		s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", receipt.Profile.ConfigRevision, "model", receipt.Profile.Model, "model_digest", receipt.Profile.ModelDigest, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "replay")
		return semanticReceiptWire(receipt, true), nil
	}
	memory := engine.Memories[in.MemoryID]
	if memory == nil {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory is unavailable or stale.", "memory_missing")
	}
	if memory.UpdatedAt.UTC().Format(time.RFC3339Nano) != in.ExpectedUpdatedAt {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst, "The selected memory changed. Reload it before embedding.", "updated_at_mismatch")
	}
	subject, content := memory.Subject, memory.Content
	s.mu.Unlock()

	input := content
	if subject != "" {
		input = subject + "\n" + content
	}
	ctx = context.WithValue(ctx, embeddingTraceKey{}, in)
	vector, profile, err := s.generateEmbedding(ctx, input)
	if err != nil {
		return seam.PalaceEmbedReceipt{}, err
	}
	if !validEmbeddingVector(vector) || profile.InputScheme != embeddingInputScheme || profile.Model == "" || profile.ModelDigest == "" || profile.Dimensions != len(vector) {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryUnknown, "The embedding provider returned an unusable result.", "invalid_embedding_result")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceEmbedReceipt{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err = s.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryReconcileFirst, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if receipt, ok, refusal := s.embedReceipt(engine, writer, in); refusal != nil {
		return seam.PalaceEmbedReceipt{}, refusal
	} else if ok {
		if receipt.RequestDigest != digest || receipt.Database != in.Database || receipt.MemoryID != in.MemoryID || receipt.SourceUpdatedAt != in.ExpectedUpdatedAt {
			s.semanticDiagnostic("error", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "outcome", "conflict", "cause", "command_payload_conflict")
			return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The semantic embed command conflicts with an existing receipt.", "command_payload_conflict")
		}
		s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", receipt.Profile.ConfigRevision, "model", receipt.Profile.Model, "model_digest", receipt.Profile.ModelDigest, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "replay")
		return semanticReceiptWire(receipt, true), nil
	}
	current := engine.Memories[in.MemoryID]
	if current == nil || current.UpdatedAt.UTC().Format(time.RFC3339Nano) != in.ExpectedUpdatedAt {
		s.semanticDiagnostic("error", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", in.ExpectedUpdatedAt, "outcome", "rejected", "cause", "updated_at_mismatch")
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The memory changed while it was being embedded.", "updated_at_mismatch")
	}
	candidate := cloneSnapshot(engine)
	updated := detached(*candidate.Memories[in.MemoryID])
	updated.Vector = append([]float32(nil), vector...)
	updated.EmbedModel = profile.Model
	updated.EmbedModelVersion = embeddingInputScheme
	updated.EmbedModelDigest = profile.ModelDigest
	candidate.Memories[in.MemoryID] = &updated
	if job, ok := candidate.AutoEmbeds[in.MemoryID]; ok && job.UpdatedAt == in.ExpectedUpdatedAt {
		job.State, job.Cause = "indexed", ""
		candidate.AutoEmbeds[in.MemoryID] = job
	}
	savedAt := time.Now().UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(input))
	receipt := semanticEmbeddingReceipt{CommandID: in.CommandID, RequestDigest: digest, Database: in.Database, MemoryID: in.MemoryID,
		SourceUpdatedAt: in.ExpectedUpdatedAt, InputSHA256: hex.EncodeToString(sum[:]), InputBytes: len([]byte(input)), Profile: profile, SavedAt: savedAt, Writer: stampPtr(writer)}
	candidate.EmbeddingReceipts[receiptKeyFor(receipt.Writer, in.CommandID)] = receipt
	s.engines[in.Database] = candidate
	if err := s.saveSnapshotLocked(in.Database); err != nil {
		s.engines[in.Database] = engine
		s.semanticDiagnostic("error", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", profile.ConfigRevision, "model", profile.Model, "model_digest", profile.ModelDigest, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "failed", "cause", "snapshot_save_failed")
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst, "The embedding could not be persisted.", "snapshot_save_failed")
	}
	s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", profile.ConfigRevision, "model", profile.Model, "model_digest", profile.ModelDigest, "dimensions", profile.Dimensions, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "applied")
	return semanticReceiptWire(receipt, false), nil
}

var _ seam.PalaceSemanticService = (*Store)(nil)
