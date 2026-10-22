package conversation

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ListWorkExecutions(ctx context.Context, after int64, limit int) (seam.WorkExecutionPage, error) {
	var out seam.WorkExecutionPage
	if after < 0 || limit < 0 || limit > 100 {
		return out, admissionProtocol("execution_page_bounds", "Execution page bounds are invalid.")
	}
	if limit == 0 {
		limit = 25
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT work_origin_id,producer_key FROM work_execution_enrollments WHERE sequence>? ORDER BY sequence LIMIT ?`, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var ids [][2]string
	for rows.Next() {
		var id, key string
		if err = rows.Scan(&id, &key); err != nil {
			return out, err
		}
		ids = append(ids, [2]string{id, key})
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	if err = rows.Close(); err != nil {
		return out, err
	}
	out.HasMore = len(ids) > limit
	if out.HasMore {
		ids = ids[:limit]
	}
	for _, id := range ids {
		entry, e := s.readExecutionEnrollment(ctx, tx, id[1], seam.OpaqueID(id[0]))
		if e != nil {
			return out, e
		}
		out.Entries = append(out.Entries, entry)
	}
	out.ThroughSequence = after
	if len(out.Entries) > 0 {
		out.ThroughSequence = out.Entries[len(out.Entries)-1].Sequence
	}
	raw, _ := json.Marshal(out)
	if len(raw) > 16<<20 {
		return seam.WorkExecutionPage{}, admissionProtocol("execution_page_bounds", "The execution page exceeds its bound.")
	}
	return out, nil
}
