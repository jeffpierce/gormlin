package usage

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RetainedOperationModelWindow returns an earlier admission's structured window,
// never counters from that admission. The caller retains the latest input usage
// and qualifies the returned window's observation provenance independently.
func (s *Store) RetainedOperationModelWindow(ctx context.Context, latest seam.UsageAttribution) (*seam.UsageAttemptView, error) {
	if latest.OperationID == "" || latest.ConversationID == "" || latest.AttemptID == "" ||
		latest.SelectedRouteModel == nil || latest.AdmittedAt.IsZero() {
		return nil, errors.New("operation window scope is incomplete")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Close()
	rows, err := tx.Query(ctx, `SELECT projection_json FROM usage_attempts
	 WHERE operation_id=? AND conversation_id=? AND admitted_ns<=? AND attempt_id<>?
	 AND COALESCE(json_extract(attribution_json,'$.purpose'),'') <> 'context_compaction'
	 AND json_extract(attribution_json,'$.model_window.input_token_limit') > 0
	 ORDER BY admitted_ns DESC,attempt_id DESC`, string(latest.OperationID), string(latest.ConversationID),
		latest.AdmittedAt.UnixNano(), string(latest.AttemptID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var view seam.UsageAttemptView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			return nil, err
		}
		a := view.Attribution
		if a.OperationID != latest.OperationID || a.ConversationID != latest.ConversationID {
			return nil, errors.New("operation window scope mismatch")
		}
		if a.SelectedRouteModel != nil && a.ModelWindow != nil &&
			seam.SameRouteModelSelection(a.SelectedRouteModel.RouteModelIntent, latest.SelectedRouteModel.RouteModelIntent) {
			return &view, nil
		}
	}
	return nil, rows.Err()
}
