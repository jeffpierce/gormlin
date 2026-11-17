package continuationpolicy

import "github.com/jeffpierce/gormlin/internal/seam"

// laterTurnsLeaveThread answers whether a thread found on an earlier line
// still holds the conversation, and names the import reason when it does not.
//
// Every head committed since that line must be a turn on the selected
// account, route and model; a turn answered on another selection, or a head
// no turn committed, is not in that thread.
//
// A native turn that started in Codex now saves its own line whatever its
// outcome, so a later same-selection head without a line was saved before
// that: a stopped or failed turn then continued the head's thread when the
// head had a line, and the turn after it started a new thread nobody recorded.
// So the first such head is in the found thread and a second one is not. A
// later line that names no started turn (Codex never ran it) never leaves the
// thread.
func laterTurnsLeaveThread(ev seam.ContinuationEvidence, source *seam.ContinuationThreadSource) string {
	if source == nil {
		return ""
	}
	unrecorded := 0
	for _, later := range source.Later {
		if later.Binding == nil || !sameNativeSelection(*later.Binding, ev.Binding) || !sameRouteModelSelection(later.RouteModel, ev.RouteModel) {
			return "selection_changed_since_thread_import"
		}
		if later.NativeLine {
			continue
		}
		unrecorded++
		if unrecorded > 1 {
			return "later_turn_thread_unrecorded_import"
		}
	}
	return ""
}
