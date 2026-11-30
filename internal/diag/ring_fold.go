package diag

import "strings"

// alsoEndedKey is the row attribute listing the parent units that ended with
// this row's cause, each "unit_kind outcome", newest last.
const alsoEndedKey = "also_ended"

// foldRow folds e into the row in rows that already recorded its cause: a
// unit event naming cause_event_id (unit_recorded.go) whose event is still a
// row of the same trace. Only unit events fold, and only into a unit event's
// row: a plain record carrying the key is a row of its own.
// That row gains e's unit kind and outcome under also_ended and keeps its
// place, its level and its badge count; e adds no row and no count. It
// reports false, and e stays a row of its own, when e names no event or the
// named row is gone (rolled off, or not imported).
func foldRow(rows []Entry, e Entry) bool {
	id := e.Attrs[KeyCauseEventID]
	if id == "" || !e.unitEvent {
		return false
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
		return true
	}
	return false
}
