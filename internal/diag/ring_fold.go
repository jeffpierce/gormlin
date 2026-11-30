package diag

import "strings"

// alsoEndedKey is the row attribute listing the parent units that ended with
// this row's cause, each "unit_kind outcome", newest last.
const alsoEndedKey = "also_ended"

// foldRow folds e into the row in rows that already recorded its cause: an
// event naming cause_event_id (unit_recorded.go) whose event is still a row.
// That row gains e's unit kind and outcome under also_ended and keeps its
// place, its level and its badge count; e adds no row and no count. It
// reports false, and e stays a row of its own, when e names no event or the
// named row is gone (rolled off, or not imported).
func foldRow(rows []Entry, e Entry) bool {
	id := e.Attrs[KeyCauseEventID]
	if id == "" {
		return false
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Attrs["event_id"] != id {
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
