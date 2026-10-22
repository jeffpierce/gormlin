package discord

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) ReadDiscordDeliveryHistory(ctx context.Context, endpoint seam.SurfaceEndpoint,
	query seam.DiscordDeliveryHistoryQuery) (seam.DiscordDeliveryHistoryPage, error) {
	if endpoint != h.endpoint {
		return seam.DiscordDeliveryHistoryPage{}, errors.New("Discord history endpoint does not match this host")
	}
	return h.sink.ReadDiscordDeliveryHistory(ctx, endpoint, query)
}

func (h *Host) RerouteDiscordDelivery(ctx context.Context, endpoint seam.SurfaceEndpoint,
	command seam.DiscordDeliveryReroute) (seam.DiscordDelivery, error) {
	if endpoint != h.endpoint {
		return seam.DiscordDelivery{}, errors.New("Discord reroute endpoint does not match this host")
	}
	h.mu.Lock()
	ready, destination := h.ready && h.settings.Enabled, h.dest
	h.mu.Unlock()
	if !ready {
		return seam.DiscordDelivery{}, errors.New("Discord rerouting requires the currently configured destination to be authenticated")
	}
	return h.sink.RerouteDiscordDelivery(ctx, endpoint, command.DeliveryID, destination, command.CommandID)
}

var _ seam.DiscordDeliveryOperator = (*Host)(nil)
