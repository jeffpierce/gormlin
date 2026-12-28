package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// rendererSourceRetained marks a renderer rect reused because the current
// stage rect is empty (Browser panel hidden). The rect's origin stays in
// rendererRectSource and is logged as retained_from.
const rendererSourceRetained = "retained"

// resolveRendererRect takes only a short state snapshot before a native wait.
// Latest shell-stage geometry stays distinct from the retained viewport.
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
			} else {
				b.log.Debug("browser renderer preflight unavailable", "module", "browser", "handle", handle, "cause", err)
			}
		}
		args = append(args, "retained_from", origin, "ever_shown", everShown)
	}
	b.log.Info("browser renderer viewport", args...)
}

// ensureRendererViewport repairs geometry before target measurement/input, even
// when the Browser stage has never been shown. It does not change visibility.
func (b *browserWiring) ensureRendererViewport(ctx context.Context, handle cef.Handle, inputAction bool) error {
	visibilityCtx := context.Background()
	if inputAction {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Second)
		defer cancel()
		visibilityCtx = ctx
	}
	b.mu.Lock()
	stage, visible, holes := b.stageRect, b.stageVisible, cloneStageOcclusions(b.stageOcclusions)
	tabID, adapter, zoom := b.activeTabID, b.adapter, b.stageZoom
	tab := b.tabs[handle]
	if b.activeHandle != handle || tab == nil || adapter == nil || !tab.Key.Valid() {
		b.mu.Unlock()
		return fmt.Errorf("browser target changed before viewport preparation")
	}
	key := tab.Key
	b.mu.Unlock()
	// The person moved or resized the pane meanwhile: their own change has set
	// the newer geometry, so this one is dropped and the action goes on.
	var moved atomic.Bool
	guard := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		current := b.tabs[handle]
		if b.adapter != adapter || b.activeHandle != handle || b.activeTabID != tabID || current == nil || current.Key != key {
			return fmt.Errorf("browser target changed during viewport preparation")
		}
		if b.stageRect != stage || b.stageVisible != visible || b.stageZoom != zoom || !sameBrowserOcclusions(b.stageOcclusions, holes) {
			moved.Store(true)
			return fmt.Errorf("browser geometry changed during viewport preparation")
		}
		return b.secureHiddenLocked(handle, key)
	}
	renderer, source, err := b.resolveRendererRect(ctx, adapter.host, stage)
	if err != nil {
		return err
	}
	_, err = adapter.host.ApplyBrowserPresentation(ctx, key, stage, renderer, holes, zoom, visible, guard).Wait(ctx)
	var pending *cef.PresentationError
	if errors.As(err, &pending) && pending.Secondary && runtime.GOOS == "darwin" {
		b.log.Warn("browser tab presentation pending", "effect", "native_presentation_retained", "module", "browser", "handle", handle, "cause", pending.Cause)
		err = nil // The viewport applied; the platform retains its secondary retry.
	}
	if err == nil {
		err = guard()
	}
	if moved.Load() {
		return nil
	}
	if err != nil {
		return err
	}
	b.rememberRendererRect(renderer, source)
	b.logRendererRect(ctx, handle, "mutation", source, stage, renderer, visible)
	b.logNativeVisibility(visibilityCtx, handle, tabID, "mutation", operationCause(ctx, "host_startup"), visible)
	return nil
}
