package main

import (
	"context"
	"errors"
	"runtime"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// StageRect serializes shell geometry with tab identity and observed shell zoom.
// Device scale belongs to the native backing store, separately from app zoom.
func (b *browserWiring) StageRect(ev bridge.StageRectEvent) {
	if b.gate.EngineMissing {
		return
	}
	b.presentationMu.Lock()
	defer b.presentationMu.Unlock()
	b.mu.Lock()
	host, handle, tabID := b.adapter, b.activeHandle, b.activeTabID
	previousVisible := b.stageVisible
	firstShow := ev.Visible && !b.stageShownOnce
	b.mu.Unlock()
	cause := stageVisibilityCause(ev, previousVisible)
	transitionLogged := false
	// Stage hiding is independent of zoom/renderer geometry availability.
	if host != nil && handle != 0 && !ev.Visible {
		hideErr := host.host.Show(handle, false)
		if hideErr != nil {
			b.log.Warn("browser stage hide failed", "effect", "tab_may_stay_visible", "module", "browser", "handle", handle, "visibility_cause", cause, "cause", hideErr)
		}
		b.mu.Lock()
		b.stageVisible, b.surfaceVisible = false, false
		b.mu.Unlock()
		if previousVisible {
			b.logStageTransition(handle, tabID, cause, previousVisible, ev, false, hideErr)
			transitionLogged = true
		}
	}
	zoom := 1.0
	if host != nil {
		var err error
		var epoch uint64
		zoom, epoch, err = host.host.AppliedShellZoom(context.Background())
		if err != nil {
			b.log.Warn("browser stage zoom observation unavailable", "effect", "page_zoom_may_be_out_of_step_with_the_shell", "module", string(seam.ModuleBrowser), "cause", err, "retry", "current_shell_remeasure")
			return
		}
		if ev.Visible && (ev.ProjectionEpoch != strconv.FormatUint(epoch, 10) || ev.ProjectionZoom != zoom) {
			_ = host.host.RequestStageRemeasure()
			b.log.Debug("browser geometry awaiting current shell measurement", "module", "browser", "cause", "projection_observation_changed", "epoch", epoch)
			return
		}
	} else if ev.Visible {
		return // Host startup asks for current shell geometry.
	}
	scale := browserStageScale(ev.DPR, zoom)
	left, top := nativeStagePixel(ev.X*scale), nativeStagePixel(ev.Y*scale)
	width, height := nativeStagePixel(ev.W*scale), nativeStagePixel(ev.H*scale)
	if runtime.GOOS == "darwin" {
		width, height = nativeStagePixel((ev.X+ev.W)*scale)-left, nativeStagePixel((ev.Y+ev.H)*scale)-top
	}
	rect := cef.Rect{X: int32(left), Y: int32(top), W: int32(width), H: int32(height)}
	holes := stageOcclusions(ev, rect, zoom)
	b.mu.Lock()
	b.stageRect, b.stageVisible, b.stageZoom = rect, ev.Visible, zoom
	b.stageShownOnce = b.stageShownOnce || ev.Visible
	b.stageOcclusions = cloneStageOcclusions(holes)
	b.mu.Unlock()
	if previousVisible != ev.Visible && !transitionLogged {
		b.logStageTransition(handle, tabID, cause, previousVisible, ev, firstShow, nil)
	}
	if host == nil || handle == 0 {
		b.mu.Lock()
		if rect.W > 0 && rect.H > 0 {
			b.rendererRect, b.rendererRectSource = rect, "stage"
		}
		b.mu.Unlock()
		return
	}
	renderer, source, resolveErr := b.resolveRendererRect(context.Background(), host.host, rect)
	if resolveErr != nil {
		b.log.Warn("browser renderer viewport unavailable", "effect", "page_view_not_placed", "module", "browser", "handle", handle, "cause", resolveErr)
		_ = host.host.Show(handle, false)
		b.mu.Lock()
		b.surfaceVisible = false
		b.mu.Unlock()
		return
	}
	err, presentationErr := host.host.ApplyPresentation(handle, renderer, holes, zoom, ev.Visible)
	if err != nil {
		b.log.Warn("browser stage apply failed", "effect", "page_view_not_updated_remeasure_requested", "module", string(seam.ModuleBrowser), "handle", handle, "tab_id", tabID, "cause", err)
		_ = host.host.RequestStageRemeasure()
		return
	}
	if presentationErr != nil {
		b.log.Warn("browser stage presentation pending", "effect", "tab_not_yet_shown_retrying", "module", string(seam.ModuleBrowser), "handle", handle, "tab_id", tabID, "cause", presentationErr, "retry", "automatic")
	}
	effectiveVisible := ev.Visible
	if runtime.GOOS != "darwin" {
		effectiveVisible = ev.Visible && presentationErr == nil
	}
	if previousVisible && !effectiveVisible {
		if shellHandle, ok := b.sh.CEFShellHandle(); ok {
			_ = host.host.Focus(shellHandle)
		}
	}
	b.logNativeVisibility(handle, tabID, "stage.rect", cause, effectiveVisible)
	b.logNativeOcclusion(handle, tabID, "stage.rect", len(holes), presentationErr)
	b.rememberRendererRect(renderer, source)
	b.logRendererRect(context.Background(), handle, "stage.rect", source, rect, renderer, ev.Visible)
	b.mu.Lock()
	shouldReplay := effectiveVisible && !b.surfaceVisible
	b.surfaceVisible = effectiveVisible
	b.mu.Unlock()
	if shouldReplay {
		b.postState()
	}
}

// applyTabPresentation is called under presentationMu. A native mask/cursor
// retry cannot refuse selection of an otherwise live tab. Windows retains its
// existing region failure semantics.
func (b *browserWiring) applyTabPresentation(handle cef.Handle, rect cef.Rect, holes []cef.OcclusionRect, visible bool) error {
	b.mu.Lock()
	zoom := b.stageZoom
	b.mu.Unlock()
	renderer, source, resolveErr := b.resolveRendererRect(context.Background(), b.adapter.host, rect)
	if resolveErr != nil {
		return resolveErr
	}
	err, presentationErr := b.adapter.host.ApplyPresentation(handle, renderer, holes, zoom, visible)
	if runtime.GOOS == "darwin" && errors.Is(err, cef.ErrStageMeasurementPending) {
		b.log.Debug("browser selected tab awaiting current geometry", "module", "browser", "handle", handle, "cause", err, "retry", "current_shell_remeasure")
		return nil
	}
	if presentationErr != nil {
		b.log.Warn("browser tab presentation pending", "effect", "tab_not_yet_shown_retrying", "module", string(seam.ModuleBrowser), "handle", handle, "cause", presentationErr, "retry", "automatic")
		if runtime.GOOS != "darwin" {
			return presentationErr
		}
	}
	if err == nil {
		b.rememberRendererRect(renderer, source)
	}
	return err
}
