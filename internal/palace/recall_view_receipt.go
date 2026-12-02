package palace

// recall_view_receipt.go — the recall receipt's engine_source and
// lock_hold_ms (gormlin_bugs:580): whether the call's views shared the
// published engines or had to reload one from disk, and how long acquiring
// them held the Store lock.

import "github.com/jeffpierce/gormlin/internal/diag"

func recordRecallView(unit *diag.Unit, view View) {
	if v, ok := view.(*storeView); ok {
		unit.Set("engine_source", v.source)
		unit.Set("lock_hold_ms", v.held.Milliseconds())
	}
}

func recordRecallViews(unit *diag.Unit, views ViewSet) {
	set, ok := views.(*storeViewSet)
	if !ok {
		return
	}
	source := engineSourcePublished
	for _, view := range set.views {
		if view != nil && view.source == engineSourceReloaded {
			source = engineSourceReloaded
		}
	}
	unit.Set("engine_source", source)
	unit.Set("lock_hold_ms", set.held.Milliseconds())
}
