package conversation

import (
	"context"
	"errors"
)

// SettleInterruptedDispatches is the boot-time chat sweep. Unknown or live
// previous owners are left for the same automatic observation loop used by a
// later send; no GUI hold or manual reconcile action is created.
func (s *Store) SettleInterruptedDispatches(ctx context.Context) error {
	if s.currentEndpoint == nil {
		return errors.New("conversation: current endpoint is not registered")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT operation_id FROM dispatch_intents WHERE active=1
		AND json_extract(origin_json,'$.origin.kind')='local-gui'
		AND (json_extract(origin_json,'$.endpoint.endpoint_id')<>? OR json_extract(origin_json,'$.endpoint.endpoint_generation')<>?)
		ORDER BY accepted_at,operation_id`, s.currentEndpoint.EndpointID, s.currentEndpoint.Generation)
	if err != nil {
		_ = tx.Close()
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			_ = tx.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		_ = tx.Close()
		return err
	}
	_ = rows.Close()
	if err := tx.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		settled, err := s.healActiveDispatch(ctx, id)
		if err != nil {
			var retry interruptedRetryError
			if errors.As(err, &retry) {
				cause := ""
				if retry.Err != nil {
					cause = retry.Err.Error() // local ledger/file error text; no transcript bodies
				}
				s.log.Warn("conversation.dispatch.interrupted_observation_pending", "module", "conversation", "operation_id", id, "cause_type", retry.Cause, "cause", cause)
				continue
			}
			return err
		}
		if !settled {
			s.log.Info("conversation.dispatch.interrupted_retained", "module", "conversation", "operation_id", id)
		}
	}
	return nil
}
