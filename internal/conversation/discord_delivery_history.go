package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ReadDiscordDeliveryHistory(ctx context.Context, endpoint seam.SurfaceEndpoint,
	query seam.DiscordDeliveryHistoryQuery) (seam.DiscordDeliveryHistoryPage, error) {
	out := seam.DiscordDeliveryHistoryPage{Items: []seam.DiscordDeliveryHistoryItem{}}
	limit := query.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return out, admissionProtocol("discord_history_limit", "Discord delivery history page size must be between 1 and 100.")
	}
	if err := requireEndpointTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	ordered := st.orderedDeliveries(endpoint.EndpointID)
	start := 0
	if query.BeforeDeliveryID != "" {
		start = -1
		for i, r := range ordered {
			if r.delivery.DeliveryID == query.BeforeDeliveryID {
				start = i + 1
				break
			}
		}
		if start < 0 {
			return out, admissionProtocol("discord_history_cursor_unknown", "The Discord delivery history cursor is no longer available.")
		}
	}
	page := ordered[start:]
	more := len(page) > limit
	if more {
		page = page[:limit]
	}
	for _, r := range page {
		attempts := append([]seam.DiscordDeliveryAttemptReceipt{}, r.attempts...)
		out.Items = append(out.Items, seam.DiscordDeliveryHistoryItem{Delivery: r.delivery, Attempts: attempts})
	}
	if more && len(page) > 0 {
		out.NextBeforeDeliveryID = page[len(page)-1].delivery.DeliveryID
	}
	return out, nil
}
