package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateNativeCompactionIntent keeps the one real check: the intent's head
// is still the conversation's head.
func validateNativeCompactionIntent(ctx context.Context, intent seam.NativeContextCompactionIntent) error {
	return validateNativeCompactionTarget(ctx, intent.Target, true)
}
