package main

import (
	"context"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// Existing prompt presentation is nongranting close-safe work. All other new
// effects recheck the caller's cancellation/work epoch at native entry.
func (b *browserWiring) ordinaryEffectContext(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if scope, _ := ctx.Value(browserSelectionScopeKey{}).(browserSelectionScope); scope.id != 0 {
		return ctx
	}
	return cef.WithAdditionalInputGuard(ctx, func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.admitOrdinaryMutationLocked(ctx)
	})
}
