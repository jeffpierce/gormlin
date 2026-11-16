package alerts

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sentToasts struct{ notices []ToastNotice }

func (s *sentToasts) Available() bool { return true }
func (s *sentToasts) Send(_ context.Context, n ToastNotice) error {
	s.notices = append(s.notices, n)
	return nil
}

// Which events reach which channel: a badge switch exists only for what the
// badge counts, only a hold and a ceiling stop toast by default, a toast
// switched on for any other kind sends one, and parks under one ceiling stop
// toast once.
func TestEveryOfferedSwitchDelivers(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	prefs, err := store.Preferences(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range prefs {
		if p.Channel == seam.AlertBadge && !badgeCounts(p.EventKind) {
			t.Fatalf("badge switch offered for %s, which the badge never counts", p.EventKind)
		}
		wantToast := p.EventKind == seam.AlertTaskHolding || p.EventKind == seam.AlertCeilingReached
		if p.Channel == seam.AlertOSToast && p.Enabled != wantToast {
			t.Fatalf("os_toast default for %s = %v, want %v", p.EventKind, p.Enabled, wantToast)
		}
	}
	if _, err := store.Apply(ctx, seam.AlertPreferenceCommand{EventKind: seam.AlertTaskFailed, Channel: seam.AlertBadge, Enabled: true}); err == nil {
		t.Fatal("a badge switch for failed tasks was saved although nothing would count it")
	}
	if _, err := store.Apply(ctx, seam.AlertPreferenceCommand{EventKind: seam.AlertTaskFailed, Channel: seam.AlertOSToast, Enabled: true}); err != nil {
		t.Fatal(err)
	}

	sender := &sentToasts{}
	toast := NewToastDelivery(store, sender, nil)
	toast.SetLaneNames(func(context.Context, seam.RequestLimitScope) string { return "Gemini" })
	start := time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	stop := CeilingStop{Measure: "money", PolicyID: "p1", Limit: "10 USD", WindowStart: start, WindowEnd: start.Add(7 * 24 * time.Hour)}
	store.Record(seam.AlertEvent{ID: "failed:j1", EventKind: seam.AlertTaskFailed, RunID: "j1"})
	store.RecordCeilingStop(seam.AlertEvent{ID: "policy-park:a", EventKind: seam.AlertCeilingReached, PolicyParkID: "a"}, stop)
	store.RecordCeilingStop(seam.AlertEvent{ID: "policy-park:b", EventKind: seam.AlertCeilingReached, PolicyParkID: "b"}, stop)
	toast.deliver(ctx)

	titles := map[string]int{}
	for _, n := range sender.notices {
		titles[n.Title]++
	}
	if titles["A task failed"] != 1 || titles["Gemini reached its weekly ceiling"] != 1 || len(sender.notices) != 2 {
		t.Fatalf("toasts sent = %v, want one failed-task toast and one ceiling toast", titles)
	}
}

type discordState struct {
	configured, ready bool
}

func (d discordState) AlertDestination(context.Context) (seam.DiscordDestination, bool, bool, int64, error) {
	return seam.DiscordDestination{IntegrationID: "i", OperatorID: "o", DMChannelID: "c", BindingRev: 1, ConfigRev: 1}, d.configured, d.ready, 1, nil
}
func (discordState) SendAlert(context.Context, seam.DiscordDestination, seam.AlertEvent) (string, string, string, time.Duration) {
	return "delivered", "m", "", 0
}

// The Discord column reads as working only when Discord can carry a notice now
// or once it reconnects; with Discord not set up its switches are unavailable.
func TestDiscordColumnFollowsTheConnection(t *testing.T) {
	ctx := context.Background()
	a := NewAuthority(nil, nil, nil, nil)
	if got := a.discordCapability(ctx); got.Supported {
		t.Fatalf("no Discord host: %+v", got)
	}
	for _, c := range []struct {
		state               discordState
		supported, degraded bool
	}{{discordState{}, false, false}, {discordState{configured: true}, true, true}, {discordState{configured: true, ready: true}, true, false}} {
		a.SetDiscordSender(c.state)
		if got := a.discordCapability(ctx); got.Supported != c.supported || got.Degraded != c.degraded || got.Reason == "" {
			t.Fatalf("%+v: capability %+v", c.state, got)
		}
	}
}
