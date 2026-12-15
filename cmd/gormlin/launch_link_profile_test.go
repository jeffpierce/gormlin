//go:build windows || darwin

package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/nativealert"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// recordBootAlerts replaces the modal boot dialog with a recorder for one test.
func recordBootAlerts(t *testing.T) *[]nativealert.Alert {
	t.Helper()
	shown := &[]nativealert.Alert{}
	previous := presentBootAlert
	presentBootAlert = func(alert nativealert.Alert) error { *shown = append(*shown, alert); return nil }
	t.Cleanup(func() { presentBootAlert = previous })
	return shown
}

// A link that names no profile (the Discord alert link, a toast raised before
// toasts carried their profile) or cannot be read at all opens the profile a
// bare launch opens, here the default-profile selector's, and is handed to
// the host running it. It is never a start-up failure.
func TestProfilelessLinkOpensTheDefaultProfile(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	shown := recordBootAlerts(t)
	discordLink := alerts.ToastLaunchArgument(seam.AlertEvent{ID: "event-from-elsewhere", EventKind: seam.AlertTaskFailed})
	for name, uri := range map[string]string{"names no profile": discordLink, "unreadable": "gormlin://alert/open?hold_generation=x"} {
		t.Run(name, func(t *testing.T) {
			*shown = nil
			home, root := t.TempDir(), filepath.Join(t.TempDir(), "default-profile")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(home, preferredProfileFile), []byte(root), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("USERPROFILE", home)
			t.Setenv("HOME", home)
			primary, err := singleinstance.Acquire(root, log)
			if err != nil || !primary.Primary() {
				t.Fatalf("claim isolated default profile: %v", err)
			}
			defer primary.Close()
			var stdout, stderr bytes.Buffer
			if code := boot(cliFlags{activationURI: uri, logLevel: "info", logLevelSet: true}, &stdout, &stderr, Gate{}, nil); code != exitOK || len(*shown) != 0 {
				t.Fatalf("link launch exited %d with boot alerts %+v: %s", code, *shown, stderr.String())
			}
			if !strings.Contains(stderr.String(), "profile_source=default_profile") {
				t.Fatalf("the profile choice was not logged with its reason: %s", stderr.String())
			}
			select {
			case got := <-primary.Activations():
				if got != uri {
					t.Fatalf("default profile's host received %q, want %q", got, uri)
				}
			case <-time.After(time.Second):
				t.Fatal("link was not handed to the default profile's running host")
			}
		})
	}
}

// A link that names a profile which no longer exists is refused with its cause,
// and nothing is handed to any running host.
func TestLinkNamingAMissingProfileIsRefusedWithItsCause(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	shown := recordBootAlerts(t)
	running := filepath.Join(t.TempDir(), "running")
	primary, err := singleinstance.Acquire(running, log)
	if err != nil || !primary.Primary() {
		t.Fatalf("claim isolated primary: %v", err)
	}
	defer primary.Close()
	link := alerts.ActivationPrefix + url.Values{"profile_root": {filepath.Join(t.TempDir(), "removed")}, "event_id": {"probe"}}.Encode()
	var stdout, stderr bytes.Buffer
	if code := boot(cliFlags{dataRoot: running, activationURI: link, exitAfterSeconds: -1}, &stdout, &stderr, Gate{}, nil); code == exitOK {
		t.Fatalf("a link naming a missing profile was opened: %s", stdout.String())
	}
	if len(*shown) != 1 || !strings.Contains((*shown)[0].Body, "cannot be opened") {
		t.Fatalf("boot alerts = %+v, want one naming the cause", *shown)
	}
	select {
	case got := <-primary.Activations():
		t.Fatalf("refused link reached a running host: %q", got)
	default:
	}
}
