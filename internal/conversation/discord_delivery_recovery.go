package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecoverDiscordDeliveries converts an interrupted in-flight REST attempt to
// an explicit uncertain result. A restart never blindly recreates its message.
func (s *Store) RecoverDiscordDeliveries(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = requireEndpointTx(ctx, tx, endpoint); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = tx.Exec(ctx, `UPDATE discord_delivery_attempts SET status='uncertain',cause='host stopped during Discord request',finished_at=?
		WHERE status='sending' AND delivery_id IN (SELECT delivery_id FROM discord_frame_deliveries WHERE endpoint_id=?)`, now, string(endpoint.EndpointID)); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE discord_frame_deliveries SET status='uncertain',cause='host stopped during Discord request',updated_at=?
		WHERE endpoint_id=? AND status='sending'`, now, string(endpoint.EndpointID)); err != nil {
		return err
	}
	return tx.Commit()
}
