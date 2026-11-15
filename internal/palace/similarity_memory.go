package palace

import (
	"context"

	"golang.org/x/sync/semaphore"
)

// Reservations cover similarity-owned working buffers across databases,
// including an in-flight reader until its reply transfers to its caller.
var similarityMemory = semaphore.NewWeighted(ProjectionMaxRetainedBytes)

const similarityWorkingReserve int64 = 1 << 20

func reserveSimilarityMemory(ctx context.Context, bytes int64) (func(), error) {
	if bytes < 0 || bytes > ProjectionMaxRetainedBytes {
		return nil, projectionUnavailable("The similarity result exceeds the available working memory.", CauseProjectionBoundExceeded)
	}
	if bytes == 0 {
		bytes = 1
	}
	if err := similarityMemory.Acquire(ctx, bytes); err != nil {
		return nil, err
	}
	return func() { similarityMemory.Release(bytes) }, nil
}

// A builder already owns a database gate and its bookkeeping reservation.
// Waiting there for additional memory could let queued gate users consume
// the remaining budget and deadlock the builder. Refuse that attempt instead;
// its prior complete generation remains available and the caller may retry.
func tryReserveSimilarityMemory(ctx context.Context, bytes int64) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if bytes <= 0 || bytes > ProjectionMaxRetainedBytes {
		return nil, projectionUnavailable("The similarity working set exceeds the available memory.", CauseProjectionBoundExceeded)
	}
	if !similarityMemory.TryAcquire(bytes) {
		return nil, projectionUnavailable("Similarity working memory is busy. Retry when other work finishes.", CauseProjectionBoundExceeded)
	}
	if err := ctx.Err(); err != nil {
		similarityMemory.Release(bytes)
		return nil, err
	}
	return func() { similarityMemory.Release(bytes) }, nil
}
