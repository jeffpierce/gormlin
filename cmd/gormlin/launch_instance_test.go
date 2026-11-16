//go:build windows || darwin

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/nativealert"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

func TestSecondaryBootAcknowledgesLaunchBeforeOpeningTargetProfile(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The boot alert is a modal dialog; record it so a failure reports here.
	var shown []nativealert.Alert
	previous := presentBootAlert
	presentBootAlert = func(alert nativealert.Alert) error { shown = append(shown, alert); return nil }
	t.Cleanup(func() { presentBootAlert = previous })
	for _, uri := range []string{"", "gormlin://alert/open?event_id=instance-probe"} {
		t.Run(uri, func(t *testing.T) {
			shown = nil
			root := filepath.Join(t.TempDir(), "target")
			primary, err := singleinstance.Acquire(root, log)
			if err != nil || !primary.Primary() {
				t.Fatalf("claim isolated primary: %v", err)
			}
			defer primary.Close()
			var stdout, stderr bytes.Buffer
			if code := boot(cliFlags{dataRoot: root, activationURI: uri}, &stdout, &stderr, Gate{}, nil); code != exitOK {
				t.Fatalf("secondary boot exited %d (boot alerts %+v): %s", code, shown, stderr.String())
			}
			if len(shown) != 0 {
				t.Fatalf("secondary boot raised a boot alert: %+v", shown)
			}
			want := uri
			if want == "" {
				want = singleinstance.FocusPayload
			}
			select {
			case got := <-primary.Activations():
				if got != want {
					t.Fatalf("primary received %q, want %q", got, want)
				}
			case <-time.After(time.Second):
				t.Fatal("secondary claimed success without delivery to primary")
			}
			for _, name := range []string{"jobs", "logs", "palace"} {
				if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
					t.Fatalf("secondary touched target %s: %v", name, err)
				}
			}
		})
	}
}

func TestOrdinaryLaunchFocusWaitsForBoundWindowConsumer(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	relay := newActivationRelay(context.Background(), log)
	focused := make(chan struct{}, 1)
	relay.Deliver(singleinstance.FocusPayload)
	if len(relay.pending) != 1 {
		t.Fatal("early launch focus was lost before window composition")
	}
	relay.Bind(alerts.NewAuthority(nil, nil, nil, log), func() (string, error) {
		focused <- struct{}{}
		return "normal", nil
	})
	select {
	case <-focused:
	case <-time.After(time.Second):
		t.Fatal("held ordinary launch did not reach the bound focus consumer")
	}
}
