package message

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workingTurnPersistenceTimeout = 5 * time.Second

// workingTurnPersistenceContext is intentionally detached only for the
// journal write of content that the provider or host has already produced.
// Callers must not pass it to provider, tool, wait, Steer, or continuation
// code: the original operation context still owns those effects.
func workingTurnPersistenceContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), workingTurnPersistenceTimeout)
}

func workingTurnAppendDiagnostic(err error) (string, string) {
	if errors.Is(err, context.Canceled) {
		return string(seam.CodeCancelled), "working_turn_persistence_cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "unclassified", "working_turn_persistence_deadline"
	}
	return "unclassified", "working_turn_append"
}
