package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func composeAlertsAuthority(l *ledger.Ledger, cfg *config.Authority, policy seam.RequestPolicyReader, log *slog.Logger) seam.AlertsAuthority {
	authority := alerts.NewAuthority(alerts.NewStore(l, log), cfg, policy, log)
	if money, ok := policy.(seam.MoneyPolicyReader); ok {
		authority.SetMoneyPolicyReader(money)
	}
	return authority
}

// composeAlerts returns the concrete authority, not the seam interface: the
// activation route (activation.go) hands it a window focus path and resolves
// activations through it, and neither verb belongs on the page-facing seam.
func composeAlerts(l *ledger.Ledger, cfg *config.Authority, policy seam.RequestPolicyReader,
	targets seam.RequestTargetsProjector,
	hwnd uintptr, taskbarReady <-chan struct{}, taskbarReadyError func() error, log *slog.Logger) (*alerts.Authority, *alertDeliveries) {
	store := alerts.NewStore(l, log)
	authority := alerts.NewAuthority(store, cfg, policy, log)
	if money, ok := policy.(seam.MoneyPolicyReader); ok {
		authority.SetMoneyPolicyReader(money)
	}
	authority.SetRequestTargets(targets)
	sender := alerts.NewNativeToastSender(log)
	authority.SetToastSender(sender)
	badge := alerts.NewTaskbarBadgeSender(hwnd, taskbarReady, taskbarReadyError, log)
	authority.SetTaskbarBadgeSender(badge)
	authority.SetInAppConsumer(true)
	return authority, &alertDeliveries{authority: authority, store: store, toast: alerts.NewToastDelivery(store, sender, log), badge: alerts.NewTaskbarBadgeDelivery(authority, badge, log)}
}

// One window owns both native deliveries and closes them before the HWND.
type alertDeliveries struct {
	authority *alerts.Authority
	store     *alerts.Store
	toast     *alerts.ToastDelivery
	badge     *alerts.TaskbarBadgeDelivery
	discord   *alerts.DiscordDelivery
}

func (d *alertDeliveries) AttachDiscord(ctx context.Context, sender *discord.Host, log *slog.Logger) error {
	if d == nil || sender == nil {
		return errors.New("alerts: Discord notification host unavailable")
	}
	d.authority.SetDiscordSender(sender)
	d.discord = alerts.NewDiscordDelivery(d.store, sender, log)
	return d.discord.Start(ctx)
}

func (d *alertDeliveries) Start(ctx context.Context) error {
	return errors.Join(d.toast.Start(ctx), d.badge.Start(ctx))
}
func (d *alertDeliveries) Close() {
	if d == nil {
		return
	}
	d.badge.Close()
	d.toast.Close()
	d.discord.Close()
}
