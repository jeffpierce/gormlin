package main

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/wheel"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *cefBrowserHost) MouseWheel(ctx context.Context, x, y, dx, dy float64) error {
	return a.host.MouseWheelContext(withTargetDispatch(ctx), a.currentHandle(ctx), int32(x), int32(y), int32(dx), int32(dy))
}

// withTargetDispatch adds the bound browser target to an action's input
// dispatch receipt (written by the CEF host just before the native unit).
// target_bound=false means the unit used the then-active handle.
func withTargetDispatch(ctx context.Context) context.Context {
	binding, bound := browserTargetFromContext(ctx)
	if !bound {
		return diag.WithDispatchAttrs(ctx, slog.Bool("target_bound", false))
	}
	return diag.WithDispatchAttrs(ctx, slog.Bool("target_bound", true),
		slog.String("target_id", binding.targetID), slog.Uint64("target_generation", binding.generation))
}

func (a *cefBrowserHost) ResolvePixelWheel(ctx context.Context, dx, dy int32) (wheel.Resolution, error) {
	if err := ctx.Err(); err != nil {
		return wheel.Resolution{}, err
	}
	return wheel.Resolve(dx, dy)
}

func (d cefDOM) ReadViewport(ctx context.Context, expected *seam.BrowserReadContext) (dom.ViewportRead, error) {
	return dom.NativeReadViewport(ctx, d.hostAdapter.nativeRead, expected)
}
