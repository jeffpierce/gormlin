package alerts

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// Synthetic wire support only: no OS sender, notification or desktop is invoked.
func TestActivationProfileWireIsolation(t *testing.T) {
	event := seam.AlertEvent{ID: "same-event", EventKind: seam.AlertTaskHolding, HoldID: "hold", HoldGeneration: 7, RunID: strings.Repeat("x", 2048)}
	a := ToastNotice{ProfileRoot: "C:\\Profiles\\A & B", Event: event}
	b := ToastNotice{ProfileRoot: "C:\\Profiles\\C", Event: event}
	parsed, err := ParseActivation(a.LaunchArgument())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.ProfileRoot != a.ProfileRoot || parsed.EventID != event.ID || parsed.HoldGeneration != 7 {
		t.Fatalf("identity changed: %+v", parsed)
	}
	if parsed.RunID != "" {
		t.Fatal("oversized convenience coordinate retained")
	}
	if a.Tag() == b.Tag() {
		t.Fatal("profiles collide in native center")
	}
	if len(a.LaunchArgument()) > maxToastLaunchBytes {
		t.Fatal("activation exceeds bound")
	}
}

func TestNativeActivationFIFOAcrossReceiverBinding(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	SetNativeActivationReceiver(nil)
	defer SetNativeActivationReceiver(nil)
	first, release, completed := make(chan struct{}), make(chan struct{}), make(chan string, 3)
	deliverNativeActivation("gormlin://alert/open?event_id=first", log)
	deliverNativeActivation("gormlin://alert/open?event_id=second", log)
	done := make(chan struct{})
	go func() {
		SetNativeActivationReceiver(func(uri string) {
			if strings.Contains(uri, "first") {
				close(first)
				<-release
			}
			completed <- uri
		})
		close(done)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal("held native click not started")
	}
	deliverNativeActivation("gormlin://alert/open?event_id=third", log)
	select {
	case <-completed:
		t.Fatal("later native click overtook held click")
	default:
	}
	close(release)
	for _, name := range []string{"first", "second", "third"} {
		select {
		case uri := <-completed:
			if !strings.Contains(uri, name) {
				t.Fatalf("wanted %s got %s", name, uri)
			}
		case <-ctx.Done():
			t.Fatal("native click lost")
		}
	}
	<-done
}
