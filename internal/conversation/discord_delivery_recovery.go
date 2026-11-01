package conversation

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RecoverDiscordDeliveries converts an interrupted in-flight REST attempt to
// an explicit interrupted result. A message is never blindly recreated.
func (s *Store) RecoverDiscordDeliveries(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	if _, _, _, err = files.RebuildDiscordRoutes(); err != nil {
		return err
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now().UTC()
	for _, rec := range st.deliveries {
		if rec.delivery.Status != "sending" {
			continue
		}
		for i := range rec.attempts {
			if rec.attempts[i].Status == "sending" {
				rec.attempts[i].Status, rec.attempts[i].Cause, rec.attempts[i].FinishedAt = "interrupted", "host stopped during Discord request", now
			}
		}
		rec.delivery.Status, rec.delivery.Cause, rec.delivery.UpdatedAt = "interrupted", "host stopped during Discord request", now
		s.log.Info("conversation.discord.delivery_interrupted", "module", "conversation", "delivery_id", rec.delivery.DeliveryID, "cause", rec.delivery.Cause)
	}
	return nil
}
