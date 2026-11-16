package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/alerts"
	"github.com/jeffpierce/gormlin/internal/appdata"
)

// A gormlin: link opens one profile, chosen in this order:
//   - the profile the link names (a delivered toast carries its own); a named
//     profile that does not exist or cannot be opened is refused with its cause;
//   - the data root the launch names with --data-root;
//   - the profile a bare launch opens: the default-profile selector, else the
//     application default.
//
// A link is never refused for naming no profile, and an unreadable link is not
// a start-up failure: the host that receives it records it and says so in the
// app. No profile path is ever required of a link sent to an outside service.
func notificationProfileFlags(flags cliFlags, log *slog.Logger) (cliFlags, error) {
	if !alerts.IsActivationURI(flags.activationURI) {
		return flags, nil
	}
	activation, parseErr := alerts.ParseActivation(flags.activationURI)
	if parseErr == nil && activation.ProfileRoot != "" {
		return linkNamedProfile(flags, activation, log)
	}
	attrs := []any{"module", "alerts", "receipt", true, "link_readable", parseErr == nil, "event_id", activation.EventID}
	if parseErr != nil {
		attrs = append(attrs, "link_cause", parseErr.Error(), "effect", "the_receiving_host_reports_the_unreadable_link_in_the_app")
	}
	if flags.dataRoot != "" && !flags.dataRootFromProfile {
		flags.linkProfileSource = "named_by_launch"
		log.Info("notification profile selected", append(attrs, "profile_source", flags.linkProfileSource,
			"cause", "link_names_no_profile", "data_root", flags.dataRoot)...)
		return flags, nil
	}
	if flags.dataRoot == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return flags, &linkProfileError{stage: "user-home", err: fmt.Errorf("resolve user home: %w", err)}
		}
		root, err := readPreferredProfileRoot(home)
		if err != nil {
			return flags, &linkProfileError{stage: "profile-selector", err: err}
		}
		if root != "" {
			flags.dataRoot, flags.dataRootFromProfile = root, true
		}
	}
	flags.linkProfileSource = "default_profile"
	attrs = append(attrs, "profile_source", flags.linkProfileSource, "cause", "link_and_launch_name_no_profile")
	if flags.dataRoot != "" {
		log.Info("notification profile selected", append(attrs, "default_from", "default-profile-selector", "data_root", flags.dataRoot)...)
	} else if root, err := appdata.DefaultRoot(); err == nil {
		log.Info("notification profile selected", append(attrs, "default_from", "application-default", "data_root", root)...)
	} else {
		log.Info("notification profile selected", append(attrs, "default_from", "application-default", "default_root_cause", err.Error())...)
	}
	return flags, nil
}

// linkNamedProfile opens the profile a link names, or refuses with the cause
// when that profile does not exist or cannot be opened. A removed profile is
// refused rather than silently creating an empty replacement.
func linkNamedProfile(flags cliFlags, activation alerts.Activation, log *slog.Logger) (cliFlags, error) {
	if !filepath.IsAbs(activation.ProfileRoot) {
		return flags, fmt.Errorf("the profile this link names is not an absolute folder path")
	}
	info, err := os.Stat(activation.ProfileRoot)
	if err != nil {
		return flags, fmt.Errorf("the profile this link names cannot be opened: %w", err)
	}
	if !info.IsDir() {
		return flags, fmt.Errorf("the profile this link names is not a folder: %s", activation.ProfileRoot)
	}
	// Copying another profile into the one a link names would overwrite it.
	if flags.adoptProfileFrom != "" {
		return flags, fmt.Errorf("a launch that copies a profile cannot also open a link that names one")
	}
	flags.dataRoot = filepath.Clean(activation.ProfileRoot)
	flags.dataRootFromProfile = false
	flags.linkProfileSource = "named_by_link"
	log.Info("notification profile selected", "module", "alerts", "receipt", true, "link_readable", true,
		"profile_source", flags.linkProfileSource, "data_root", flags.dataRoot, "event_id", activation.EventID)
	return flags, nil
}

// linkProfileError carries the boot stage of a profile failure that a bare
// launch would also hit (the user home, the default-profile selector), so the
// alert names that stage rather than the link.
type linkProfileError struct {
	stage string
	err   error
}

func (e *linkProfileError) Error() string { return e.err.Error() }
func (e *linkProfileError) Unwrap() error { return e.err }

// linkProfileStage is the boot stage a link-profile failure is reported under.
func linkProfileStage(err error) string {
	var typed *linkProfileError
	if errors.As(err, &typed) {
		return typed.stage
	}
	return "activation-forward"
}
