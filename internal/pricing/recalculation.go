package pricing

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func refreshRecalculationKey(estimateID, snapshotID seam.OpaqueID) string {
	return "refresh-recalc:" + string(estimateID) + ":" + string(snapshotID)
}

func (s *Store) recalculationFor(ctx context.Context, estimateID, snapshotID seam.OpaqueID) (seam.PricingEstimate, bool, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	defer tx.Close()
	var raw string
	err = tx.QueryRow(ctx, `SELECT result_json FROM pricing_estimates WHERE original_estimate_id=? AND snapshot_id=? AND idempotence_key=? ORDER BY calculated_at DESC,estimate_id DESC LIMIT 1`,
		string(estimateID), string(snapshotID), refreshRecalculationKey(estimateID, snapshotID)).Scan(&raw)
	if err == sql.ErrNoRows {
		return seam.PricingEstimate{}, false, nil
	}
	if err != nil {
		return seam.PricingEstimate{}, false, err
	}
	var estimate seam.PricingEstimate
	if err = json.Unmarshal([]byte(raw), &estimate); err != nil {
		return seam.PricingEstimate{}, false, fmt.Errorf("pricing: stored recalculation invalid")
	}
	return estimate, true, nil
}
