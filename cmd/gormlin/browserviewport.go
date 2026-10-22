package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// rendererSourceRetained marks a renderer rect reused because the current
// stage rect is empty (Browser panel hidden). The rect's origin stays in
// rendererRectSource and is logged as retained_from.
const rendererSourceRetained = "retained"

// resolveRendererRect runs under presentationMu, outside mu. Latest shell-stage
// visibility/geometry remains distinct from the retained renderer viewport.
func (b *browserWiring) resolveRendererRect(ctx context.Context, host *cef.Host, stage cef.Rect) (cef.Rect, string, error) {
	if stage.W > 0 && stage.H > 0 {
		return stage, "stage", nil
	}
	b.mu.Lock()
	retained := b.rendererRect
	b.mu.Unlock()
	if retained.W > 0 && retained.H > 0 {
		return retained, rendererSourceRetained, nil
	}
	shellHandle, ok := b.sh.CEFShellHandle()
	if !ok {
		return cef.Rect{}, "", fmt.Errorf("browser renderer viewport: shell content unavailable")
	}
	content, err := host.ContentBoundsContext(ctx, shellHandle)
	if err != nil {
		return cef.Rect{}, "", fmt.Errorf("browser renderer viewport: %w", err)
	}
	return cef.Rect{W: content.W, H: content.H}, "native_shell_content", nil
}

// rememberRendererRect keeps the rect's origin when it was only retained.
func (b *browserWiring) rememberRendererRect(rect cef.Rect, source string) {
	b.mu.Lock()
	b.rendererRect = rect
	if source != rendererSourceRetained {
		b.rendererRectSource = source
	}
	b.mu.Unlock()
}

// logRendererRect: a retained rect is logged as such, with its origin and the
// native ever_shown flag, so a hidden-after-shown tab is not mistaken for one
// measured from the live stage.
func (b *browserWiring) logRendererRect(ctx context.Context, handle cef.Handle, phase, source string, stage, renderer cef.Rect, visible bool) {
	execution := tools.ExecutionContextFrom(ctx)
	args := []any{"module", "browser", "receipt", true,
		"operation_id", execution.OperationID, "tool_call_id", execution.ToolCallID,
		"handle", handle, "phase", phase, "source", source,
		"stage_rect", stage, "renderer_rect", renderer, "stage_visible", visible}
	if source == rendererSourceRetained {
		b.mu.Lock()
		origin := b.rendererRectSource
		b.mu.Unlock()
		everShown := "unavailable"
		if b.adapter != nil && b.adapter.host != nil && handle != 0 {
			if preflight, err := b.adapter.host.SurfacePreflightContext(ctx, handle); err == nil {
				everShown = preflight.EverShown
			}
		}
		args = append(args, "retained_from", origin, "ever_shown", everShown)
	}
	b.log.Info("browser renderer viewport", args...)
}

// ensureRendererViewport repairs geometry before target measurement/input, even
// when the Browser stage has never been shown. It does not change visibility.
func (b *browserWiring) ensureRendererViewport(ctx context.Context, handle cef.Handle) error {
	b.presentationMu.Lock()
	defer b.presentationMu.Unlock()
	b.mu.Lock()
	stage, visible, holes := b.stageRect, b.stageVisible, cloneStageOcclusions(b.stageOcclusions)
	tabID := b.activeTabID
	if b.activeHandle != handle {
		b.mu.Unlock()
		return fmt.Errorf("browser target changed before viewport preparation")
	}
	b.mu.Unlock()
	renderer, source, err := b.resolveRendererRect(ctx, b.adapter.host, stage)
	if err != nil {
		return err
	}
	// applyTabPresentation re-resolves the nonzero renderer rect as "stage";
	// restore the retained rect's real origin afterwards.
	origin := source
	if source == rendererSourceRetained {
		b.mu.Lock()
		origin = b.rendererRectSource
		b.mu.Unlock()
	}
	if err = b.applyTabPresentation(handle, renderer, holes, visible); err != nil {
		return err
	}
	b.rememberRendererRect(renderer, origin)
	b.logRendererRect(ctx, handle, "mutation", source, stage, renderer, visible)
	b.logNativeVisibility(handle, tabID, "mutation", operationCause(ctx, "host_startup"), visible)
	return nil
}
