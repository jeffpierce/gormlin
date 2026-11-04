package anthropic

import (
	"context"
	"errors"
	"log/slog"
)

func logStreamDecodeFailure(log *slog.Logger, ctx context.Context, decodeErr, observeErr error) {
	if isExpectedStreamCancellation(ctx, decodeErr) && observeErr == nil {
		log.Info("anthropic: stream cancelled", "receipt", true, "cause", "context_canceled")
		return
	}
	if observeErr != nil {
		log.Error("anthropic: stream decode failed", "err", decodeErr, "usage_observation_error", observeErr, "effect", "usage for this turn may be missing from the log")
		return
	}
	log.Warn("anthropic: stream decode failed", "err", decodeErr, "effect", "turn failed; partial reply discarded")
}

func isExpectedStreamCancellation(ctx context.Context, err error) bool {
	if ctx == nil || ctx.Err() != context.Canceled || err == nil {
		return false
	}
	for err != nil {
		if err == context.Canceled {
			return true
		}
		if _, joined := err.(interface{ Unwrap() []error }); joined {
			return false
		}
		err = errors.Unwrap(err)
	}
	return false
}
