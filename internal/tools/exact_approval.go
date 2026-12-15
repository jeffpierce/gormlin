package tools

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/toolperm"
)

type exactApprovalKey struct{}

// WithExactApproval supplies the host's exact-effect authority to a tool.
func WithExactApproval(ctx context.Context, approve func(context.Context, toolperm.ExactEffect, func(context.Context) error) error) context.Context {
	return context.WithValue(ctx, exactApprovalKey{}, approve)
}

// ApproveExactEffect consumes a one-shot approval and performs the route's
// live check. A covered route must fail closed if the host didn't wire it.
func ApproveExactEffect(ctx context.Context, effect toolperm.ExactEffect, recheck func(context.Context) error) error {
	approve, _ := ctx.Value(exactApprovalKey{}).(func(context.Context, toolperm.ExactEffect, func(context.Context) error) error)
	if approve == nil {
		return fmt.Errorf("ERR-EXACT-APPROVAL-UNAVAILABLE: This action needs approval, but the approval service is unavailable. It was not run.")
	}
	return approve(ctx, effect, recheck)
}
