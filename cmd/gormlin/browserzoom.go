package main

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// applyPageZoom serializes a keyboard zoom with tab changes and presentation
// updates. The CEF call carries the exact human ownership revision to the
// native effect boundary, where it is checked again immediately before zoom.
func (b *browserWiring) applyPageZoom(ctx context.Context, handle cef.Handle, action, receiptID string) error {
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
		"receipt_id", receiptID, "action", action, "handle", handle,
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
		b.log.Warn("browser page zoom decision", fields...)
		return err
	}
	fields = append(fields, "old_level", before.Level, "old_factor", before.Factor,
		"old_epoch", before.Epoch, "new_level", after.Level, "new_factor", after.Factor,
		"new_epoch", after.Epoch, "outcome", "applied")
	b.log.Info("browser page zoom decision", fields...)
	// The percent is what the operator sees in the chrome after the step.
	b.mu.Lock()
	b.chrome.zoom = &bridge.BrowserZoom{ReceiptID: receiptID, Percent: int(math.Round(after.Factor * 100))}
	b.mu.Unlock()
	b.postState()
	return nil
}

func (b *browserWiring) pageZoomRejected(fields []any, code string, err error) error {
	fields = append(fields, "outcome", "rejected", "error_code", code, "error", err.Error())
	b.log.Warn("browser page zoom decision", fields...)
	return fmt.Errorf("browser page zoom %s: %w", code, err)
}
