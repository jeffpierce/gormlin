package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// collapseResultRows makes a child record hold one row per result id, which
// every writer and the publication path assume. A result written twice (a
// retried write that had landed, or a file an earlier version wrote) keeps
// its last row, the one a reload always kept, plus a closeout marker that any
// of its rows carried. Publication progress and publication receipts keep
// their last entry per result id the same way. It runs wherever a record is
// read from its job file to be used or rewritten, so the next write stores the
// collapsed record. It reports how many rows and entries it dropped.
func (rec *childOriginRecord) collapseResultRows() int {
	results, dropped := lastPerResult(rec.Results, func(o seam.ChildResultObservation) seam.OpaqueID { return o.ResultID },
		func(last *seam.ChildResultObservation, earlier seam.ChildResultObservation) {
			if last.CloseoutRolloverCommandID == "" {
				last.CloseoutRolloverCommandID = earlier.CloseoutRolloverCommandID
			}
		})
	progress, droppedProgress := lastPerResult(rec.PublicationProgress, func(p childPublicationProgress) seam.OpaqueID { return p.Publication.ResultID }, nil)
	publications, droppedPublications := lastPerResult(rec.Publications, func(p seam.ChildResultPublication) seam.OpaqueID { return p.ResultID }, nil)
	rec.Results, rec.PublicationProgress, rec.Publications = results, progress, publications
	return dropped + droppedProgress + droppedPublications
}

// lastPerResult keeps one entry per id, at the place of its first entry, with
// the content of its last; keep lets the last take a field from an earlier one.
func lastPerResult[T any](rows []T, id func(T) seam.OpaqueID, keep func(last *T, earlier T)) ([]T, int) {
	if len(rows) < 2 {
		return rows, 0
	}
	at := make(map[seam.OpaqueID]int, len(rows))
	out := make([]T, 0, len(rows))
	for _, row := range rows {
		i, seen := at[id(row)]
		if !seen {
			at[id(row)] = len(out)
			out = append(out, row)
			continue
		}
		if keep != nil {
			keep(&row, out[i])
		}
		out[i] = row
	}
	if len(out) == len(rows) {
		return rows, 0
	}
	return out, len(rows) - len(out)
}
