package conversation

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusalLog logs a refused request at the level its cause deserves. A typed
// refusal is the product's designed answer, reported back to the caller where
// they acted, so it is an INFO receipt. An untyped failure, or a producer that
// is not wired, is a fault the operator should see, so it is a WARN.
func refusalLog(log *slog.Logger, err error, msg string, args ...any) {
	var typed seam.TypedError
	designed := errors.As(err, &typed) && typed.Code != seam.CodeRouteUnavailable
	if typed.UnderlyingCause.Type == "producer_resource_refused" && typed.UnderlyingCause.Message != "" {
		args = append(args, "dependency_cause", typed.UnderlyingCause.Message)
	}
	args = append(args, "effect", "the request was refused and the caller sees the cause")
	if designed {
		log.Log(context.Background(), slog.LevelInfo, msg, append(args, "receipt", true)...)
		return
	}
	log.Log(context.Background(), slog.LevelWarn, msg, args...)
}
