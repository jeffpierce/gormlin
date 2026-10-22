package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

func queuedHandoffTime(result seam.LiveControlResult) any {
	if result.SteerDelivery == nil || result.SteerDelivery.HandedAt.IsZero() {
		return nil
	}
	return result.SteerDelivery.HandedAt.UTC().Format(time.RFC3339Nano)
}

func sameQueuedDeliveryFacts(old, next seam.QueuedSteerDelivery) error {
	changed := old.Mode != "" && next.Mode != "" && old.Mode != next.Mode ||
		old.Boundary != "" && next.Boundary != "" && old.Boundary != next.Boundary ||
		old.DeliveryInvocationID != "" && next.DeliveryInvocationID != "" && old.DeliveryInvocationID != next.DeliveryInvocationID ||
		!old.QueuedAt.IsZero() && !next.QueuedAt.IsZero() && !old.QueuedAt.Equal(next.QueuedAt) ||
		!old.HandedAt.IsZero() && !next.HandedAt.IsZero() && !old.HandedAt.Equal(next.HandedAt)
	if changed {
		return admissionConflict("live_control_delivery_changed", "Recorded ordinary delivery facts cannot change after observation.")
	}
	return nil
}
