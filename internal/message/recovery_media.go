package message

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) readCompletedRecovery(ctx context.Context, reader seam.ProviderCompletedReader, attempt seam.SavedProviderAttempt, credential seam.CredentialHandle) seam.RecoveredProviderResponse {
	if withMedia, ok := reader.(seam.ProviderCompletedMediaReader); ok {
		store := &generatedMediaStore{writer: a.mediaObjects, log: a.log.With("operation_id", attempt.OperationID, "decision_point", "recovery_media")}
		return withMedia.ReadCompletedWithMedia(ctx, attempt, credential, store)
	}
	return reader.ReadCompleted(ctx, attempt, credential)
}
