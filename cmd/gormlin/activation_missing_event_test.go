package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A link whose event the chosen profile does not hold is resolved in the app:
// the running host publishes one plain line saying what it could not find, and
// nothing about it is a start-up failure.
func TestLinkToAnEventThisProfileLacksIsAnInAppLine(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	authority := alerts.NewAuthority(alerts.NewStore(h, log), nil, nil, log)
	relay := newActivationRelay(context.Background(), log)
	relay.resolve(authority, alerts.ToastLaunchArgument(seam.AlertEvent{ID: "event-from-elsewhere", EventKind: seam.AlertTaskFailed}))
	got := authority.CurrentActivation()
	if got == nil || got.Target != seam.AlertActivationUnavailable || got.EventID != "event-from-elsewhere" ||
		strings.TrimSpace(got.Reason) == "" || strings.ContainsAny(got.Reason, "\r\n") {
		t.Fatalf("activation = %+v, want the missing event published as one plain line", got)
	}
}
