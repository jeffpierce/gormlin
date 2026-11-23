package main

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// composeAlerts builds the process's one alerts store and returns the concrete authority, not the seam interface: the
// activation route (activation.go) hands it a window focus path and resolves
// activations through it, and neither verb belongs on the page-facing seam.
func composeAlerts(l *homes.Homes, cfg *config.Authority, policy seam.RequestPolicyReader,
	targets seam.RequestTargetsProjector,
	hwnd uintptr, taskbarReady <-chan struct{}, taskbarReadyError func() error, log *slog.Logger) (*alerts.Authority, *alertDeliveries) {
	store := alerts.NewStore(l, log)
	store.LoadDeliveryLog() // a few ms; the prime that reads every Jobs run starts after publish (alerts_start.go)
	authority := alerts.NewAuthority(store, cfg, policy, log)
	if money, ok := policy.(seam.MoneyPolicyReader); ok {
		authority.SetMoneyPolicyReader(money)
	}
	authority.SetRequestTargets(targets)
	installSessionBudgetAlerts(store, policy)
	sender := alerts.NewNativeToastSender(log)
	authority.SetToastSender(sender)
	badge := alerts.NewTaskbarBadgeSender(hwnd, taskbarReady, taskbarReadyError, log)
	authority.SetTaskbarBadgeSender(badge)
	authority.SetInAppConsumer(true)
	toast := alerts.NewToastDelivery(store, sender, log)
	toast.SetLaneNames(authority.LaneName)
	return authority, &alertDeliveries{authority: authority, store: store, toast: toast, badge: alerts.NewTaskbarBadgeDelivery(authority, badge, log)}
}

// One window owns both native deliveries and closes them before the HWND.
type alertDeliveries struct {
	authority *alerts.Authority
	store     *alerts.Store
	toast     *alerts.ToastDelivery
	badge     *alerts.TaskbarBadgeDelivery

	mu        sync.Mutex // guards discord, published and closed
	discord   *alerts.DiscordDelivery
	published bool // startAfterPublish has run (alerts_start.go): a delivery attached later starts at once
	closed    bool
}

// AttachDiscord wires the Discord sender and makes its delivery. The delivery
// starts (its first pass reads every Jobs run and goal) in startAfterPublish,
// not here: the page does not need it to paint or send.
func (d *alertDeliveries) AttachDiscord(ctx context.Context, sender *discord.Host, log *slog.Logger) error {
	if d == nil || sender == nil {
		return errors.New("alerts: Discord notification host unavailable")
	}
	d.authority.SetDiscordSender(sender)
	delivery := alerts.NewDiscordDelivery(d.store, sender, log)
	d.mu.Lock()
	d.discord = delivery
	startNow := d.published && !d.closed
	d.mu.Unlock()
	if startNow {
		return delivery.Start(ctx)
	}
	return nil
}

func (d *alertDeliveries) Start(ctx context.Context) error {
	return errors.Join(d.toast.Start(ctx), d.badge.Start(ctx))
}
func (d *alertDeliveries) Close() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.closed = true
	discord := d.discord
	d.mu.Unlock()
	d.badge.Close()
	d.toast.Close()
	discord.Close()
}
