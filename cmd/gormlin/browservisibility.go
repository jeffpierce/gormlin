package main

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Visibility causes, named at each decision point that shows or hides a
// native Browser surface. Stage causes come from the shell's stage.rect feed;
// the rest come from the host operation that called Show/ApplyPresentation.
const (
	causeStageTabSelected   = "stage_tab_selected"   // Browser panel mounted (tab click, shortcut, link, autorun, restored layout)
	causeStageTabDeselected = "stage_tab_deselected" // Browser panel unmounted (Stage tab switched away or panel left the layout)
	causeModalCovered       = "modal_covered"        // a modal backdrop owns the panel
	causeLayoutCollapsed    = "layout_collapsed"     // panel still mounted but zero-sized
	causeLayout             = "layout"               // geometry refresh without a visibility change
	causeOperatorTabSwitch  = "operator_tab_switch"
	causeOperatorNewTab     = "operator_new_tab"
	causeAgentRequest       = "agent_request"
	causeRestore            = "restore"
	causeClosedSuccessor    = "tab_closed_successor"
	causeFinalTabRestore    = "final_tab_restore" // the last tab closed natively; Home replaces it
	causePagePopupTab       = "page_popup_tab"    // a page's tab-disposition popup, adopted as a tab
	causeContextMenuLink    = "context_menu_link" // the page menu's "Open link in new tab"
	causeViewSource         = "view_source"       // View page source, from the page menu or the keyboard
	causeSearchSelection    = "search_selection"  // the page menu's "Search the web for" the selected text
	causeOSURLOpen          = "os_url_open"       // a link or HTML file the OS handed Gormlin as the default browser
)

// stageVisibilityCause classifies one stage.rect report. The shell posts
// visible=false with an all-zero rect only when the Browser panel unmounts
// (useStageRect's synchronous unmount post); a mounted panel reports
// visible=false only when a modal covers it or it has no area.
func stageVisibilityCause(ev bridge.StageRectEvent, previousVisible bool) string {
	switch {
	case !ev.Visible && ev.X == 0 && ev.Y == 0 && ev.W == 0 && ev.H == 0:
		return causeStageTabDeselected
	case !ev.Visible && (ev.W == 0 || ev.H == 0):
		return causeLayoutCollapsed
	case !ev.Visible:
		return causeModalCovered
	case !previousVisible:
		return causeStageTabSelected
	default:
		return causeLayout
	}
}

// operationCause separates a model tool call from an operator control. A
// change the host makes for its own reason carries that reason instead
// (withVisibilityCause).
func operationCause(ctx context.Context, operator string) string {
	if ctx != nil && tools.ExecutionContextFrom(ctx).ToolCallID != "" {
		return causeAgentRequest
	}
	if ctx != nil {
		if cause, _ := ctx.Value(visibilityCauseKey{}).(string); cause != "" {
			return cause
		}
	}
	return operator
}

// visibilityCauseKey names why the host itself switched or closed a tab.
type visibilityCauseKey struct{}

func withVisibilityCause(ctx context.Context, cause string) context.Context {
	return context.WithValue(ctx, visibilityCauseKey{}, cause)
}

// logStageTransition is the receipt for a change in the shell's requested
// Browser stage visibility (b.stageVisible). It reads no native state.
func (b *browserWiring) logStageTransition(handle cef.Handle, tabID, cause string, from bool, ev bridge.StageRectEvent, firstShow bool, nativeErr error) {
	args := []any{"module", string(seam.ModuleBrowser), "receipt", true,
		"visibility_cause", cause, "from_visible", from, "to_visible", ev.Visible, "handle", handle, "tab_id", tabID,
		"stage_css_rect", fmt.Sprintf("%.0f,%.0f %.0fx%.0f", ev.X, ev.Y, ev.W, ev.H), "dpr", ev.DPR,
		"occlusions", len(ev.Occlusions), "first_show_since_boot", firstShow}
	if nativeErr != nil {
		args = append(args, "native_error", nativeErr.Error())
	}
	b.log.Info("browser stage visibility changed", args...)
}

// logNativeVisibility reads the surface back after a show/hide decision and
// names the cause. changed compares with the previous readback of this
// handle, so a transition is visible without diffing earlier lines.
func (b *browserWiring) logNativeVisibility(ctx context.Context, handle cef.Handle, tabID, phase, cause string, requested bool) *cef.WindowReadback {
	if b.adapter == nil || handle == 0 || !browserDebugEnabled(b.log) {
		return nil
	}
	rb, err := b.adapter.host.WindowReadbackContext(ctx, handle)
	if err != nil {
		b.log.Warn("browser native visibility readback failed", "effect", "visibility_not_verified", "module", string(seam.ModuleBrowser),
			"receipt", true, "phase", phase, "visibility_cause", cause, "handle", handle, "tab_id", tabID,
			"requested", requested, "error", err.Error())
		return nil
	}
	b.mu.Lock()
	if b.nativeVisible == nil {
		b.nativeVisible = make(map[cef.Handle]bool)
	}
	previous, known := b.nativeVisible[handle]
	b.nativeVisible[handle] = rb.Visible
	if len(b.nativeVisible) > 64 {
		for stale := range b.nativeVisible {
			if _, live := b.tabs[stale]; !live && stale != handle {
				delete(b.nativeVisible, stale)
			}
		}
	}
	b.mu.Unlock()
	b.log.Info("browser native visibility readback", "module", string(seam.ModuleBrowser),
		"receipt", true, "phase", phase, "visibility_cause", cause, "handle", handle, "tab_id", tabID,
		"requested", requested, "actual", rb.Visible, "changed", known && previous != rb.Visible,
		"previous_known", known, "hwnd", fmt.Sprintf("0x%X", rb.HWND),
		"rect", fmt.Sprintf("%d,%d %dx%d", rb.X, rb.Y, rb.Width, rb.Height))
	return &rb
}
