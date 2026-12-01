package fs

import (
	"context"
)

// ResolvePath shares fs read's workspace-root resolution for callers that need
// raw file bytes while applying the same host-captured workspace selection.
func ResolvePath(ctx context.Context, raw string) (string, error) {
	return resolvePath(ctx, raw)
}
