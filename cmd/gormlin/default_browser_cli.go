package main

// default_browser_cli.go -- the process edges of Gormlin as the OS's browser:
//
//   - --default-browser=status|register|unregister|make-default is an explicit
//     operational mode (installers and diagnosis use it; Admin uses the same
//     internal/defaultbrowser calls). It prints the observed state and exits.
//   - openTargetArgument recognises the URL or .html path an OS launch passes in
//     argv, so the single-instance route can carry it to the running host.
//   - registerDefaultBrowser keeps the per-user OS registration pointed at this
//     executable, the way the gormlin: protocol registration is kept.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/defaultbrowser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

func registerDefaultBrowserFlag(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.defaultBrowser, "default-browser", "",
		"operating-system browser registration, then exit (valid: status, register, unregister, make-default)")
}

// openTargetArgument finds the URL or HTML file the OS asked the browser to open
// and wraps it for the single-instance route. ok is false when argv carries none;
// tooLong is true when it carries one that cannot cross as one message.
func openTargetArgument(args []string) (payload string, present, tooLong bool) {
	for _, arg := range args {
		if alerts.IsActivationURI(arg) || !defaultbrowser.LooksLikeTarget(arg) {
			continue
		}
		payload, fits := singleinstance.OpenURLPayload(defaultbrowser.Normalize(arg))
		return payload, fits, !fits
	}
	return "", false, false
}

// runDefaultBrowserMode serves --default-browser. handled is false when the flag
// is absent.
func runDefaultBrowserMode(flags cliFlags, stdout, stderr io.Writer) (code int, handled bool) {
	if flags.defaultBrowser == "" {
		return exitOK, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var report any
	switch flags.defaultBrowser {
	case "status":
		report = defaultbrowser.Read(ctx)
	case "register":
		executable, err := os.Executable()
		if err != nil {
			fmt.Fprintf(stderr, "gormlin: resolve executable: %v\n", err)
			return exitFailure, true
		}
		log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
		cfg, _, err := resolveBootConfig(flags, bootProfile{options: config.InitialSeedOptions{FreshEmptyProviders: true}}, log)
		if err != nil {
			fmt.Fprintf(stderr, "gormlin: resolve browser profile: %v\n", err)
			return exitFailure, true
		}
		registration, err := defaultbrowser.Register(executable, cfg.DataRoot)
		if err != nil {
			fmt.Fprintf(stderr, "gormlin (%T): %v\n", err, err)
			return exitFailure, true
		}
		report = map[string]any{"registered_at": registration.Where, "changed": registration.Changed, "detail": registration.Detail, "state": defaultbrowser.Read(ctx)}
	case "unregister":
		if err := defaultbrowser.Unregister(); err != nil {
			fmt.Fprintf(stderr, "gormlin (%T): %v\n", err, err)
			return exitFailure, true
		}
		report = map[string]any{"unregistered": true, "state": defaultbrowser.Read(ctx)}
	case "make-default":
		outcome, err := defaultbrowser.MakeDefault(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "gormlin (%T): %v\n", err, err)
			return exitFailure, true
		}
		report = map[string]any{"outcome": outcome, "state": defaultbrowser.Read(ctx)}
	default:
		fmt.Fprintf(stderr, "gormlin: unknown --default-browser %q (valid: status, register, unregister, make-default)\n", flags.defaultBrowser)
		return exitUsage, true
	}
	encoded, _ := json.MarshalIndent(report, "", "  ")
	fmt.Fprintln(stdout, string(encoded))
	return exitOK, true
}

// registerDefaultBrowser points the per-user OS registration at this executable.
// A run with an explicit --data-root is a side profile (a test, a witness, a
// second install), and must not repoint the registration the primary profile's
// links depend on.
func registerDefaultBrowser(flags cliFlags, launchRoot string, log *slog.Logger) {
	if flags.dataRoot != "" && !flags.dataRootFromProfile {
		defaultbrowser.NoteRegistration("launch_with_data_root: This launch used --data-root, so Gormlin did not register itself as a browser. A normal launch registers it.")
		log.Info("default browser registration skipped", "module", string(seam.ModuleBrowser), "receipt", true,
			"cause", "explicit_data_root", "effect", "the_os_registration_keeps_pointing_at_the_primary_profile")
		return
	}
	executable, err := os.Executable()
	if err != nil {
		defaultbrowser.NoteRegistration("executable_unknown: Gormlin could not find its own executable path, so it could not register: " + err.Error())
		log.Warn("default browser not registered", "effect", "os_cannot_offer_gormlin_as_a_browser", "module", string(seam.ModuleBrowser),
			"receipt", true, "error", err.Error())
		return
	}
	registration, err := defaultbrowser.Register(executable, launchRoot)
	if err != nil {
		defaultbrowser.NoteRegistration("registration_failed: the system refused Gormlin's registration: " + err.Error())
		log.Warn("default browser not registered", "effect", "os_cannot_offer_gormlin_as_a_browser", "module", string(seam.ModuleBrowser),
			"receipt", true, "where", registration.Where, "error", err.Error())
		return
	}
	defaultbrowser.NoteRegistration("")
	state := defaultbrowser.Read(context.Background())
	log.Info("default browser registered", "module", string(seam.ModuleBrowser), "receipt", true,
		"where", registration.Where, "detail", registration.Detail, "changed", registration.Changed, "is_default", state.IsDefault, "handler", state.Handler)
}
