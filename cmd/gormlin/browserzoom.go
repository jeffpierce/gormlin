package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// applyPageZoom serializes a keyboard zoom with tab changes and presentation
// updates. The CEF call carries the exact human ownership revision to the
// native effect boundary, where it is checked again immediately before zoom.
// source is page_key, chrome_command or browser_chrome (keyboardZoomSource).
func (b *browserWiring) applyPageZoom(ctx context.Context, handle cef.Handle, action, receiptID, source string) error {
	b.presentationMu.Lock()
	defer b.presentationMu.Unlock()

	owner := b.ownerSnapshot()
	b.mu.Lock()
	tab := b.tabs[handle]
	active := handle != 0 && b.activeHandle == handle && tab != nil && !b.shuttingDown
	visible := b.stageVisible
	tabID, targetID, generation := b.activeTabID, b.targetID, b.generation
	adapter := b.adapter
	b.mu.Unlock()
	fields := []any{"module", string(seam.ModuleBrowser), "receipt", true,
		"receipt_id", receiptID, "action", action, "source", source, "handle", handle,
		"tab_id", tabID, "target_id", targetID, "generation", generation,
		"owner_state", owner.State, "owner_revision", owner.Revision, "stage_visible", visible}
	if !active || tab.Handle != handle {
		return b.pageZoomRejected(fields, "inactive_native_target", errors.New("active page changed before zoom"))
	}
	if !visible {
		return b.pageZoomRejected(fields, "stage_not_visible", errors.New("page stage is not visible"))
	}
	if b.ownership == nil || owner.State != "human" {
		return b.pageZoomRejected(fields, "human_does_not_own_input", errors.New("human does not own browser input"))
	}
	if adapter == nil || adapter.host == nil {
		return b.pageZoomRejected(fields, "native_zoom_unavailable", errors.New("native browser host unavailable"))
	}
	nativeAction := map[string]string{"page_zoom_in": "in", "page_zoom_out": "out", "page_zoom_reset": "reset"}[action]
	if nativeAction == "" {
		return b.pageZoomRejected(fields, "invalid_zoom_action", fmt.Errorf("unsupported page zoom action %q", action))
	}
	before, err := adapter.host.ObserveZoom(ctx, handle)
	if err != nil {
		return b.pageZoomRejected(fields, "zoom_observation_failed", err)
	}
	guarded := cef.WithInputGuard(ctx, b.ownership.HumanGuard(owner.Revision))
	after, err := adapter.host.ZoomContext(guarded, handle, nativeAction, nil)
	if err != nil {
		fields = append(fields, "old_level", before.Level, "old_factor", before.Factor,
			"old_epoch", before.Epoch, "outcome", "rejected", "error", err.Error())
		b.log.Warn("browser page zoom decision", append(fields, "effect", "page_zoom_not_changed")...)
		return err
	}
	fields = append(fields, "old_level", before.Level, "old_factor", before.Factor,
		"old_epoch", before.Epoch, "new_level", after.Level, "new_factor", after.Factor,
		"new_epoch", after.Epoch, "outcome", "applied")
	b.log.Info("browser page zoom decision", fields...)
	// Page browsers run with Chrome's zoom bubble off (shim_page_no_zoom_bubble),
	// so the address-bar badge fed by recordTabZoom is the only zoom indicator.
	b.log.Debug("browser page zoom indicator", "module", string(seam.ModuleBrowser), "receipt_id", receiptID,
		"tab_id", tabID, "handle", handle, "source", source, "old_percent", zoomPercent(before.Factor),
		"new_percent", zoomPercent(after.Factor), "indicator", "address_bar_badge", "chromium_zoom_bubble", "disabled")
	b.recordTabZoom(handle, after.Factor, "zoom_step")
	return nil
}

// keyboardZoomSource names the layer a zoom shortcut came from: the page's own
// key event, or Chrome's command layer (Ctrl+wheel on Windows/Linux, macOS
// menu accelerators).
func keyboardZoomSource(ev cef.Event) string {
	if ev.Keyboard.Source != "" {
		return ev.Keyboard.Source
	}
	return "page_key"
}

func zoomPercent(factor float64) int { return int(math.Round(factor * 100)) }

// recordTabZoom stores the browser-reported zoom on its tab and publishes it
// when it changed. The tab's identity travels with it in the tabs list.
func (b *browserWiring) recordTabZoom(handle cef.Handle, factor float64, cause string) {
	percent := zoomPercent(factor)
	b.mu.Lock()
	tab := b.tabs[handle]
	changed := tab != nil && tab.ZoomPercent != percent
	var tabID string
	var old int
	if changed {
		tabID, old, tab.ZoomPercent = tab.ID, tab.ZoomPercent, percent
	}
	b.mu.Unlock()
	if !changed {
		return
	}
	b.log.Info("browser tab zoom observed", "module", string(seam.ModuleBrowser), "receipt", true,
		"tab_id", tabID, "handle", handle, "cause", cause, "old_percent", old, "percent", percent)
	b.postState()
}

// refreshTabZoom reads one tab's zoom from the browser host (Chromium keeps it
// per host) after tab activation or a navigation commit. It runs off the event
// path because the read waits for CEF's UI thread.
func (b *browserWiring) refreshTabZoom(handle cef.Handle, cause string) {
	b.mu.Lock()
	adapter, live, closing := b.adapter, b.tabs[handle] != nil, b.shuttingDown
	b.mu.Unlock()
	if !live || closing || adapter == nil || adapter.host == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	state, err := adapter.host.ObserveZoom(ctx, handle)
	if err != nil {
		b.log.Debug("browser tab zoom read failed", "module", string(seam.ModuleBrowser),
			"handle", handle, "cause", cause, "error", err)
		return
	}
	b.recordTabZoom(handle, state.Factor, cause)
}

func (b *browserWiring) pageZoomRejected(fields []any, code string, err error) error {
	fields = append(fields, "outcome", "rejected", "error_code", code, "error", err.Error())
	// A guard refusing by design (wrong target, hidden stage, human not in control) is a
	// receipt; a missing native host or failed observation is a degraded zoom.
	level := slog.LevelInfo
	if code == "native_zoom_unavailable" || code == "zoom_observation_failed" {
		level = slog.LevelWarn
	}
	b.log.Log(context.Background(), level, "browser page zoom decision", append(fields, "effect", "page_zoom_not_changed")...)
	return fmt.Errorf("browser page zoom %s: %w", code, err)
}
