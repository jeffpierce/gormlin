package diag

import "strings"

// alsoEndedKey is the row attribute listing the parent units that ended with
// this row's cause, each "unit_kind outcome", newest last.
const alsoEndedKey = "also_ended"

// foldRow folds e into the row in rows that already recorded its cause: a
// unit event naming cause_event_id (unit_recorded.go) whose event is still a
// row of the same trace. Only unit events fold, and only into a unit event's
// row: a plain record carrying the key is a row of its own.
// The row keeps its cause identity and gains e's unit kind and outcome under
// also_ended. An ERROR upgrades a WARN and moves the row to the newest place
// without adding a second row. An ordinary fold stays in place. If e names
// no event or its row is gone (rolled off or not imported), e stays separate.
func foldRow(rows []Entry, e Entry) (folded, promoted bool) {
	id := e.Attrs[KeyCauseEventID]
	if id == "" || !e.unitEvent {
		return false, false
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if !rows[i].unitEvent || rows[i].Attrs["event_id"] != id || rows[i].TraceID != e.TraceID {
			continue
		}
		ended := strings.TrimSpace(e.Attrs["unit_kind"] + " " + e.Attrs["outcome"])
		if ended == "" {
			ended = e.Message
		}
		if prior := rows[i].Attrs[alsoEndedKey]; prior != "" {
			ended = prior + "; " + ended
		}
		attrs := make(map[string]string, len(rows[i].Attrs)+1)
		for k, v := range rows[i].Attrs {
			attrs[k] = v
		}
		attrs[alsoEndedKey] = bound(ended, MaxDiagnosticValue)
		rows[i].Attrs = attrs
		if CountsForBadge(e) && !CountsForBadge(rows[i]) {
			row := rows[i]
			row.Level = e.Level
			copy(rows[i:], rows[i+1:])
			rows[len(rows)-1] = row
			return true, true
		}
		return true, false
	}
	return false, false
}
