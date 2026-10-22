package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
)

// retireQualifiedNoEffectTx releases a terminal uncertain reservation only
// when every durable usage attempt proves that the provider effect boundary
// was never reached. The original receipt and transcript frame remain intact.
// This repairs older adapters that omitted Started=false on local preflight
// errors; a possible provider effect still requires ordinary recovery.
func retireQualifiedNoEffectTx(ctx context.Context, tx *ledger.WriteTx, operationID string) (bool, error) {
	var uncertainReceipts, attempts, qualified int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM receipts WHERE operation_id=? AND outcome='uncertain'`, operationID).Scan(&uncertainReceipts); err != nil {
		return false, err
	}
	if uncertainReceipts != 1 {
		return false, nil
	}
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(sum(CASE WHEN
		json_extract(projection_json,'$.no_effect_qualified')=1
		AND json_extract(projection_json,'$.effect_at') IS NULL
		AND json_extract(projection_json,'$.finished_at') IS NOT NULL
		THEN 1 ELSE 0 END),0)
		FROM usage_attempts WHERE operation_id=?`, operationID).Scan(&attempts, &qualified); err != nil {
		return false, err
	}
	if attempts == 0 || qualified != attempts {
		return false, nil
	}
	result, err := tx.Exec(ctx, `UPDATE dispatch_intents SET active=0,state='abandoned_terminal',
		terminal_reason='durable_usage_qualified_no_provider_effect'
		WHERE operation_id=? AND active=1 AND state='uncertain'`, operationID)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}
