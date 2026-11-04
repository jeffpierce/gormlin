package dag

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refusalLevel is INFO for a refusal the product is designed to produce (an
// invalid, conflicting or held request answered with a clear message) and WARN
// for any other failure, which the operator may need to act on.
func refusalLevel(err error) slog.Level {
	var typed seam.TypedError
	if errors.As(err, &typed) {
		switch typed.Code {
		case seam.CodeDAGInvalid, seam.CodeDAGConflict, seam.CodeDAGHeld:
			return slog.LevelInfo
		}
	}
	return slog.LevelWarn
}

// refusalAttrs marks an expected refusal as a durable receipt and names what
// the refusal did, so the line carries its effect whichever level it logs at.
func refusalAttrs(err error, effect string, attrs ...any) []any {
	if refusalLevel(err) == slog.LevelInfo {
		attrs = append(attrs, "receipt", true)
	}
	return append(attrs, "effect", effect)
}
