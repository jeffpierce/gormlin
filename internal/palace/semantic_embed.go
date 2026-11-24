package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EmbedMemory embeds the current saved record.
func (s *Store) EmbedMemory(ctx context.Context, in seam.PalaceEmbedRequest) (seam.PalaceEmbedReceipt, error) {
	return s.embedMemory(ctx, in, "")
}

// Workers supply the revision bound to their job. Provider work runs outside
// the Store lock, so both paths recheck the captured revision before persisting.
func (s *Store) embedMemory(ctx context.Context, in seam.PalaceEmbedRequest, workerRevision string) (seam.PalaceEmbedReceipt, error) {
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
	writer := s.writerStamp(ctx, "EmbedMemory")

	s.mu.Lock()
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	memory := engine.Memories[in.MemoryID]
	if memory == nil {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction, "The selected memory is unavailable or stale.", "memory_missing")
	}
	sourceUpdatedAt := memory.UpdatedAt.UTC().Format(time.RFC3339Nano)
	if workerRevision != "" && sourceUpdatedAt != workerRevision {
		s.mu.Unlock()
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction, "The worker target changed before embedding began.", "updated_at_mismatch")
	}
	subject, content := memory.Subject, memory.Content
	s.mu.Unlock()

	input := content
	if subject != "" {
		input = subject + "\n" + content
	}
	ctx = context.WithValue(ctx, embeddingTraceKey{}, embeddingTrace{PalaceEmbedRequest: in, sourceUpdatedAt: sourceUpdatedAt})
	vector, profile, err := s.generateEmbedding(ctx, input)
	if err != nil {
		return seam.PalaceEmbedReceipt{}, err
	}
	if !validEmbeddingVector(vector) || profile.InputScheme != embeddingInputScheme || profile.Model == "" || profile.ModelDigest == "" || profile.Dimensions != len(vector) {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeProviderRejected, seam.PhaseProvider, seam.RetryCauseDependent, "The embedding provider returned an unusable result.", "invalid_embedding_result")
	}
	if err := memoryContext(ctx); err != nil {
		return seam.PalaceEmbedReceipt{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err = s.readExistingEngineLocked(in.Database)
	if err != nil {
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetrySafeAfterBackoff, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	current := engine.Memories[in.MemoryID]
	currentUpdatedAt := ""
	if current != nil {
		currentUpdatedAt = current.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	if currentUpdatedAt != sourceUpdatedAt {
		const cause = "updated_at_mismatch"
		s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", sourceUpdatedAt, "current_updated_at", currentUpdatedAt, "outcome", "skipped", "cause", cause)
		if workerRevision != "" {
			return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeGenerationStale, seam.PhaseReconciliation, seam.RetryAfterUserAction, "The memory changed while it was being embedded.", cause)
		}
		return seam.PalaceEmbedReceipt{CommandID: in.CommandID, Database: in.Database, MemoryID: in.MemoryID, SourceUpdatedAt: sourceUpdatedAt, SkipCause: cause}, nil
	}
	candidate := cloneSnapshot(engine)
	updated := detached(*candidate.Memories[in.MemoryID])
	updated.Vector = append([]float32(nil), vector...)
	updated.EmbedModel = profile.Model
	updated.EmbedModelVersion = embeddingInputScheme
	updated.EmbedModelDigest = profile.ModelDigest
	candidate.Memories[in.MemoryID] = &updated
	if job, ok := candidate.AutoEmbeds[in.MemoryID]; ok && job.UpdatedAt == sourceUpdatedAt {
		job.State, job.Cause = "indexed", ""
		candidate.AutoEmbeds[in.MemoryID] = job
	}
	savedAt := time.Now().UTC().Format(time.RFC3339Nano)
	sum := sha256.Sum256([]byte(input))
	receipt := semanticEmbeddingReceipt{CommandID: in.CommandID, Database: in.Database, MemoryID: in.MemoryID,
		SourceUpdatedAt: sourceUpdatedAt, InputSHA256: hex.EncodeToString(sum[:]), InputBytes: len([]byte(input)), Profile: profile, SavedAt: savedAt, Writer: stampPtr(writer)}
	candidate.EmbeddingReceipts[receiptKeyFor(receipt.Writer, in.CommandID)] = receipt
	s.engines[in.Database] = candidate
	if err := s.saveSnapshotLocked(in.Database); err != nil {
		delete(s.engines, in.Database)
		s.semanticDiagnostic("error", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", profile.ConfigRevision, "model", profile.Model, "model_digest", profile.ModelDigest, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "failed", "cause", "snapshot_save_failed")
		return seam.PalaceEmbedReceipt{}, semanticError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff, "The embedding could not be persisted.", "snapshot_save_failed")
	}
	s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database, "memory_id", in.MemoryID, "source_updated_at", receipt.SourceUpdatedAt, "config_revision", profile.ConfigRevision, "model", profile.Model, "model_digest", profile.ModelDigest, "dimensions", profile.Dimensions, "input_sha256", receipt.InputSHA256, "input_bytes", receipt.InputBytes, "saved_at", receipt.SavedAt, "outcome", "applied")
	return semanticReceiptWire(receipt), nil
}

var _ seam.PalaceSemanticService = (*Store)(nil)
