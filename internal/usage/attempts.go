package usage

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// AttemptsByID reads the already-normalized per-attempt accounting projection.
// It does not reconstruct usage from observations or include unrequested IDs.
func (s *Store) AttemptsByID(ctx context.Context, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	const batchSize = 400
	unique := make([]seam.OpaqueID, 0, len(ids))
	seen := make(map[seam.OpaqueID]struct{}, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	result := make([]seam.UsageAttemptView, 0, len(unique))
	for start := 0; start < len(unique); start += batchSize {
		end := start + batchSize
		if end > len(unique) {
			end = len(unique)
		}
		batch, err := readAttemptBatch(ctx, s.ledger, unique[start:end])
		if err != nil {
			return nil, err
		}
		result = append(result, batch...)
	}
	return result, nil
}

// AttemptsByOperation returns every canonical attempt retained for exactly one
// operation. It deliberately has no summary-page cap: repairs need the whole
// finite attempt set for an operation, not a possibly incomplete prefix.
func (s *Store) AttemptsByOperation(ctx context.Context, operation seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if operation == "" {
		return nil, fmt.Errorf("usage: exact operation id required")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT attempt_id,projection_json FROM usage_attempts WHERE operation_id=? ORDER BY attempt_id`, string(operation))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := make([]seam.UsageAttemptView, 0)
	for rows.Next() {
		var id, raw string
		if err = rows.Scan(&id, &raw); err != nil {
			return nil, err
		}
		var view seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &view); err != nil {
			return nil, err
		}
		if view.Attribution.AttemptID != seam.OpaqueID(id) || view.Attribution.OperationID != operation {
			return nil, fmt.Errorf("usage: stored attempt operation association is inconsistent")
		}
		views = append(views, view)
	}
	return views, rows.Err()
}

func readAttemptBatch(ctx context.Context, l *ledger.Ledger, ids []seam.OpaqueID) ([]seam.UsageAttemptView, error) {
	if len(ids) == 0 {
		return []seam.UsageAttemptView{}, nil
	}
	placeholders := make([]byte, 0, len(ids)*2)
	args := make([]any, 0, len(ids))
	for i, id := range ids {
		if i > 0 {
			placeholders = append(placeholders, ',')
		}
		placeholders = append(placeholders, '?')
		args = append(args, string(id))
	}
	tx, err := l.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT projection_json FROM usage_attempts WHERE attempt_id IN (`+string(placeholders)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	views := make([]seam.UsageAttemptView, 0, len(ids))
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var view seam.UsageAttemptView
		if err = json.Unmarshal([]byte(raw), &view); err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, rows.Err()
}
