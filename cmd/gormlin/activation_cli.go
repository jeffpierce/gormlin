package main

// activation_cli.go -- the two startup edges of the activation route, kept out
// of main.go and boot.go so both stay under the house line limit.
//
//   - forwardActivation runs in the SECOND process, the one Windows launches for
//     the toast click. It hands the URI to the running host and exits without
//     creating a Gormlin window; a failed handoff shows the boot alert.
//   - openActivationRoute runs in the host that owns the window: it claims the
//     data root, listens for forwarded activations, and registers the protocol
//     that makes the click possible in the first place.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// forwardDeadline bounds the handoff. A handoff the running host does not
// acknowledge inside it is shown to the operator in the boot alert.
const forwardDeadline = 5 * time.Second

// launchRootFor is the data root both processes must agree on for the mutex and
// pipe names to match. It is the launch root - the flag or the path default -
// because the registered protocol command carries that exact flag value.
func launchRootFor(dataRoot string) string {
	if dataRoot != "" {
		return dataRoot
	}
	return config.PathDefaults().DataRoot
}

// forwardActivation hands one gormlin: URI to the running host.
//
// The URI is not read here. The host's alerts authority is its one reader: it
// publishes and logs an activation it cannot read, so an unreadable click is
// recorded in the host instead of ending in this process's stderr.
//
// handled is true when this process's whole job is done: either the activation
// reached the host, or the handoff failed and the boot alert named the cause. It
// is false only when no host owns this data root, in which case the caller boots
// normally and delivers the activation to itself.
//
// No Gormlin window opens on this path. A second window against one data root
// is exactly what the single-instance rule exists to prevent.
func forwardActivation(uri string, flags cliFlags, stdout, stderr io.Writer) (code int, handled bool) {
	// Warn level: the stdout receipt below is this process's report. Info-level
	// pipe chatter would compete with it, while a real cause still surfaces.
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	root := launchRootFor(flags.dataRoot)
	names := singleinstance.NamesFor(root)
	err := singleinstance.Forward(root, uri, forwardDeadline, log)
	switch {
	case err == nil:
		fmt.Fprintf(stdout, "gormlin: activation forwarded to the running host (root_key %s, uri_bytes %d)\n",
			names.Key, len(uri))
		return exitOK, true
	case errors.Is(err, singleinstance.ErrNoPrimary), errors.Is(err, singleinstance.ErrUnsupported):
		return exitOK, false
	default:
		fmt.Fprintf(stderr, "gormlin (%T): %v\n", err, err)
		alertEarlyFailure("activation-forward", err, flags, stderr)
		return exitFailure, true
	}
}

// openActivationRoute attaches the pre-boot claim to the activation consumer
// and registers the gormlin: protocol.
//
// Protocol registration failure is reported without undoing profile ownership.
func openActivationRoute(relay *activationRelay, holder *singleinstance.Holder, launchRoot string, activationURI string, log *slog.Logger) func() {
	relay.watch(holder)
	log.Info("boot receipt", append([]any{"stage", "single-instance"}, holder.Receipt()...)...)

	executable, execErr := os.Executable()
	if execErr != nil {
		log.Warn("activation protocol not registered", "effect", "notification_clicks_do_not_activate_gormlin", "module", "alerts", "receipt", true,
			"stage", "activation-protocol", "error_type", fmt.Sprintf("%T", execErr), "error", execErr.Error())
	} else if registration, regErr := alerts.RegisterActivationProtocol(executable, launchRoot, log); regErr != nil {
		// A host with no protocol handler to register (Linux) is a designed state;
		// on Windows or macOS the same error means notification clicks cannot activate Gormlin.
		level := slog.LevelWarn
		if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
			level = slog.LevelInfo
		}
		log.Log(context.Background(), level, "activation protocol not registered", "module", "alerts", "receipt", true,
			"stage", "activation-protocol", "key", registration.Key, "effect", "notification_clicks_do_not_activate_gormlin",
			"error_type", fmt.Sprintf("%T", regErr), "error", regErr.Error())
	} else {
		log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "activation-protocol",
			"key", registration.Key, "changed", registration.Changed)
	}

	// This process's own launching click, if it had one, is delivered last: the
	// listener and the protocol are already in place, so nothing is racing it.
	if activationURI != "" {
		relay.Deliver(activationURI)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if closeErr := holder.Close(); closeErr != nil {
				log.Warn("single instance release failed", "effect", "single_instance_claim_released_by_process_exit_instead", "module", "singleinstance", "receipt", true,
					"error_type", fmt.Sprintf("%T", closeErr), "error", closeErr.Error())
				return
			}
			log.Info("shutdown receipt", "module", "singleinstance", "receipt", true,
				"stage", "single-instance", "role", string(holder.Role()))
		})
	}
}
