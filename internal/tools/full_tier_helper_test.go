package tools

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var testFullTier = seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}

// fullTierContext carries the resolved tier a real dispatch freezes; a context
// without one is refused by the tool gate.
func fullTierContext(ctx context.Context) context.Context {
	return WithExecutionContext(ctx, ExecutionContext{PermissionTier: testFullTier})
}
