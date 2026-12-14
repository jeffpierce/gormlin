package discord

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) ReadDiscordDeliveryHistory(ctx context.Context, endpoint seam.SurfaceEndpoint,
	query seam.DiscordDeliveryHistoryQuery) (seam.DiscordDeliveryHistoryPage, error) {
	// One operator, one host: deliveries are recorded under the host's endpoint.
	return h.sink.ReadDiscordDeliveryHistory(ctx, h.endpoint, query)
}

func (h *Host) RerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint,
	command seam.DiscordDeliveryReroute) (seam.DiscordDelivery, error) {
	h.mu.Lock()
	ready, destination := h.ready && h.settings.Enabled, h.dest
	h.mu.Unlock()
	if !ready {
		return seam.DiscordDelivery{}, errors.New("Discord rerouting requires the currently configured destination to be authenticated")
	}
	return h.sink.RerouteDiscordDelivery(ctx, h.endpoint, command.DeliveryID, destination, command.CommandID)
}

var _ seam.DiscordDeliveryOperator = (*Host)(nil)
