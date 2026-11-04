package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/nativealert"
)

var (
	secretAssignment = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|password|secret|authorization)\b\s*[:=]\s*[^\s,;]+`)
	bearerValue      = regexp.MustCompile(`(?i)\bBearer\s+[^\s,;]+`)
)

func alertEarlyFailure(stage string, err error, flags cliFlags, stderr io.Writer) {
	if flags.noWindow || flags.dumpTranscript {
		return
	}
	showBootAlert(nil, stage, err, launchRoot(flags), stderr)
}

func alertEarlyFailureArgs(stage string, err error, args []string, stderr io.Writer) {
	var flags cliFlags
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if value, ok := boolFlagValue(arg, "--no-window", "-no-window"); ok {
			flags.noWindow = value
		}
		if value, ok := boolFlagValue(arg, "--dump-transcript", "-dump-transcript"); ok {
			flags.dumpTranscript = value
		}
		if strings.HasPrefix(arg, "--data-root=") || strings.HasPrefix(arg, "-data-root=") {
			flags.dataRoot = strings.SplitN(arg, "=", 2)[1]
		} else if (arg == "--data-root" || arg == "-data-root") && i+1 < len(args) {
			i++
			flags.dataRoot = args[i]
		}
	}
	alertEarlyFailure(stage, err, flags, stderr)
}

func boolFlagValue(arg string, names ...string) (bool, bool) {
	for _, name := range names {
		if arg == name {
			return true, true
		}
		if strings.HasPrefix(arg, name+"=") {
			value, err := strconv.ParseBool(strings.TrimPrefix(arg, name+"="))
			return err == nil && value, err == nil
		}
	}
	return false, false
}

func launchRoot(flags cliFlags) string {
	if flags.dataRoot != "" {
		return flags.dataRoot
	}
	return config.PathDefaults().DataRoot
}

func alertStage(stage string) string {
	switch stage {
	case "diag-sinks":
		return "Starting diagnostics"
	case "config-seed":
		return "Loading configuration"
	case "homes-open":
		return "Opening the data folders"
	case "config-authority":
		return "Loading settings"
	case "standing-main":
		return "Opening the main conversation"
	case "cef-gate":
		return "Starting the browser engine"
	case "user-home":
		return "Choosing the data folder"
	case "profile-selector":
		return "Choosing the data folder"
	case "cef-main-thread":
		return "Starting the application"
	default:
		return "Starting Gormlin"
	}
}

func safeAlertCause(err error) string {
	if err == nil {
		return "startup failed; see the log"
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	message = secretAssignment.ReplaceAllString(message, "$1=[redacted]")
	message = bearerValue.ReplaceAllString(message, "Bearer [redacted]")
	if message == "" {
		message = "startup failed; see the log"
	}
	return boundedAlertText(message, 420)
}

func boundedAlertText(value string, maxRunes int) string {
	runes := []rune(value)
	if len(runes) <= maxRunes {
		return value
	}
	return string(runes[:maxRunes-1]) + "…"
}

// showBootAlert is the narrow integration hook for a confirmed pre-surface
// window-creation failure. Call it only when the lifecycle owner knows no app
// surface could render; failBoot deliberately skips the ambiguous window stage.
func showBootAlert(log bootAlertLogger, stage string, err error, root string, stderr io.Writer) {
	body := fmt.Sprintf("%s\n%s: %s\nLog: %s", alertStage(stage), fmt.Sprintf("%T", err), safeAlertCause(err), filepath.Join(root, "logs", logFileName))
	showErr := nativealert.Show(nativealert.Alert{Title: "Gormlin could not start", Body: body})
	if showErr == nil {
		if log != nil {
			log.Info("boot alert shown", "module", "cli", "receipt", true, "stage", stage, "error_type", fmt.Sprintf("%T", err))
		}
		return
	}
	cause := "native_alert_failed"
	if errors.Is(showErr, nativealert.ErrNoAlertTool) {
		cause = "no_alert_tool"
	}
	if log != nil {
		log.Warn("boot alert unavailable", "effect", "boot_failure_shown_only_in_logs_and_stderr", "module", "cli", "stage", stage, "cause", cause)
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "gormlin: boot alert unavailable cause=%s\n", cause)
	}
}

type bootAlertLogger interface {
	Info(string, ...any)
	Warn(string, ...any)
}
