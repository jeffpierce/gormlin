package alerts

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Discord notice whose last line is sending (its create was in flight when
// the process ended) is held for a re-send to the destination the line pinned,
// not turned interrupted like a pending one.
func TestSendingDiscordNoticeIsHeldForResend(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := NewStore(h, nil)
	ev := seam.AlertEvent{ID: "hold:j1", EventKind: seam.AlertTaskHolding}
	dest := seam.DiscordDestination{IntegrationID: "i1", BotID: "b1", OperatorID: "op", DMChannelID: "123", BindingRev: 2, ConfigRev: 3}
	if err := first.RecordDelivery(ctx, ev, seam.AlertDiscord, "pending", ""); err != nil {
		t.Fatal(err)
	}
	first.PinDiscordNotification(ctx, ev.ID, dest)
	if err := first.BeginDiscordNotificationAttempt(ctx, ev.ID, ev.EventKind, dest, "att1", 1); err != nil {
		t.Fatal(err)
	}
	second := NewStore(h, nil)
	second.loadDeliveryLog()
	if st, _, _ := second.DeliveryState(ctx, ev.ID, seam.AlertDiscord); st != "pending" || !second.DiscordNotificationIsResend(ctx, ev.ID) {
		t.Fatalf("sending notice after restart: state %q resend %v", st, second.DiscordNotificationIsResend(ctx, ev.ID))
	}
	// The current destination may have newer revisions; the channel is what the nonce is scoped to.
	moved := dest
	moved.ConfigRev, moved.BindingRev = 9, 9
	if got, _ := second.PinDiscordNotification(ctx, ev.ID, moved); got != moved {
		t.Fatalf("re-send did not adopt the current destination of the same channel: %+v", got)
	}
	if err := second.BeginDiscordNotificationAttempt(ctx, ev.ID, ev.EventKind, moved, "att2", 1); err != nil {
		t.Fatal(err)
	}
	if err := second.FinishDiscordNotificationAttempt(ctx, ev.ID, ev.EventKind, "att2", "delivered", "m1", "", 0); err != nil {
		t.Fatal(err)
	}
	third := NewStore(h, nil)
	third.loadDeliveryLog()
	if st, _, _ := third.DeliveryState(ctx, ev.ID, seam.AlertDiscord); st != "delivered" || third.DiscordNotificationIsResend(ctx, ev.ID) {
		t.Fatalf("delivered notice after the next restart: %q", st)
	}
}
