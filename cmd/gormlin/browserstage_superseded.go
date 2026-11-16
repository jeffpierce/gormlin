package main

import (
	"errors"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// browserStageTargetSuperseded is a stage effect's guard result when the tab it
// was computed for is no longer the one on the stage. What replaced it (a newer
// tab selection, the tab's close, a native successor or a re-attached host)
// presents or hides that tab itself, so this is a replacement, not a fault.
type browserStageTargetSuperseded struct {
	reason    string
	nowHandle cef.Handle
	nowTabID  string
}

func (e *browserStageTargetSuperseded) Error() string {
	return "browser stage target superseded: " + e.reason
}

// stageTargetChangeLocked says whether the stage target captured as host,
// handle, tabID and key is still current; the caller holds b.mu. A tab whose
// native identity is not recorded yet was not replaced by anything, so that
// case stays an ordinary error.
func (b *browserWiring) stageTargetChangeLocked(host *cefBrowserHost, handle cef.Handle, tabID string, key cef.BrowserKey) error {
	tab := b.tabs[handle]
	reason := ""
	switch {
	case b.adapter != host:
		reason = "browser_host_replaced"
	case tab == nil:
		reason = "tab_closed"
	case b.activeHandle != handle || b.activeTabID != tabID:
		reason = "active_tab_changed"
	case tab.Key != key && !tab.Key.Valid():
		return errors.New("browser stage target has no recorded native identity")
	case tab.Key != key:
		reason = "native_browser_replaced"
	default:
		return nil
	}
	return &browserStageTargetSuperseded{reason: reason, nowHandle: b.activeHandle, nowTabID: b.activeTabID}
}

// stageEffectReplaced logs a stage effect whose target was replaced as the
// decision it is and reports true; any other error is left to the caller.
func (b *browserWiring) stageEffectReplaced(effect string, handle cef.Handle, tabID, cause string, err error) bool {
	var replaced *browserStageTargetSuperseded
	if !errors.As(err, &replaced) {
		return false
	}
	b.log.Info("browser stage effect replaced", "module", "browser", "effect_kind", effect, "handle", handle, "tab_id", tabID,
		"visibility_cause", cause, "reason", replaced.reason, "replaced_by_handle", replaced.nowHandle,
		"replaced_by_tab_id", replaced.nowTabID, "decision", "newer_target_owns_visibility")
	return true
}
