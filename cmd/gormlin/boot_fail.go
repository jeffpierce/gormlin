package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/appdata"
	"github.com/jeffpierce/gormlin/internal/nativealert"
)

var (
	secretAssignment = regexp.MustCompile(`(?i)\b(api[_-]?key|access[_-]?token|refresh[_-]?token|password|secret|authorization)\b\s*[:=]\s*[^\s,;]+`)
	bearerValue      = regexp.MustCompile(`(?i)\bBearer\s+[^\s,;]+`)
)

// A modal alert waits for a person before the diagnostic run timer starts.
func (f cliFlags) interactiveBoot() bool {
	return !f.noWindow && !f.dumpTranscript && f.exitAfterSeconds < 0
}

func alertEarlyFailure(stage string, err error, flags cliFlags, stderr io.Writer) {
	if !flags.interactiveBoot() {
		return
	}
	showBootAlert(nil, stage, err, "", stderr)
}

func alertEarlyFailureArgs(stage string, err error, args []string, stderr io.Writer) {
	flags := cliFlags{exitAfterSeconds: -1}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if name, value, inline := strings.Cut(arg, "="); name == "--exit-after-seconds" || name == "-exit-after-seconds" {
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if seconds, err := strconv.ParseInt(value, 0, strconv.IntSize); err == nil {
				flags.exitAfterSeconds = int(seconds)
			}
		}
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

// launchRoot is the data root the launch log lives under. The default root
// comes from appdata, which returns an error instead of panicking when the
// home folder cannot be resolved (the 'user-home' failure the alert reports).
func launchRoot(flags cliFlags) (string, error) {
	if flags.bootDataRoot != "" {
		return flags.bootDataRoot, nil
	}
	if flags.dataRoot != "" {
		return flags.dataRoot, nil
	}
	return appdata.DefaultRoot()
}

// bootStageHeadings names, in the operator's words, what was starting when
// boot failed. Every stage passed to failBoot (boot.go), preSurfaceFailure
// (window.go) and alertEarlyFailure has a row; "window" and "headless" never
// show an alert.
var bootStageHeadings = map[string]string{
	"user-home":            "Choosing the data folder",
	"profile-selector":     "Choosing the data folder",
	"cef-main-thread":      "Starting the application",
	"activation-forward":   "Opening the notification in the running Gormlin",
	"profile-adoption":     "Copying the existing profile",
	"single-instance":      "Checking for a running Gormlin",
	"diag-sinks":           "Starting diagnostics",
	"config-seed":          "Loading configuration",
	"profile-relocation":   "Updating the copied profile's folders",
	"homes-open":           "Opening the data folders",
	"jobs-interrupted":     "Checking jobs from the last session",
	"goals-interrupted":    "Checking goals from the last session",
	"config-authority":     "Loading settings",
	"transcript-authority": "Opening the conversations",
	"standing-main":        "Opening the main conversation",
	"diagnostic-wiring":    "Preparing diagnostics",
	"cef-gate":             "Starting the browser engine",
	"window-assets":        "Unpacking the app's files",
	"window-jobs":          "Starting background jobs",
	"window-tools":         "Loading tools",
	"window-computer-use":  "Starting computer use",
	"window-conversation":  "Opening the conversation",
	"window-usage":         "Loading usage records",
	"window-objects":       "Opening the image store",
	"window-shell-start":   "Opening the window",
	"window-shell-attach":  "Loading the window",
}

func alertStage(stage string) string {
	if heading, ok := bootStageHeadings[stage]; ok {
		return heading
	}
	return "Starting Gormlin"
}

func safeAlertCause(err error) string {
	if err == nil {
		return "startup failed"
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	message = secretAssignment.ReplaceAllString(message, "$1=[redacted]")
	message = bearerValue.ReplaceAllString(message, "Bearer [redacted]")
	if message == "" {
		message = "startup failed"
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

// presentBootAlert is the one native dialog path for boot failures. On Windows
// and macOS it returns when the person dismisses it; on Linux once the dialog
// process is on screen (it outlives Gormlin). A test process replaces it with
// a recorder so a boot failure is reported instead of waiting on a dialog.
var presentBootAlert = nativealert.Show

// showBootAlert is the narrow integration hook for a confirmed pre-surface
// window-creation failure. Call it only when the lifecycle owner knows no app
// surface could render; failBoot deliberately skips the ambiguous window stage.
// The alert names only an observed, existing log file. Before sink creation
// the caller supplies no path. The error's Go type goes to the log only.
// It returns "shown" or the cause the alert could not be shown.
func showBootAlert(log bootAlertLogger, stage string, err error, logPath string, stderr io.Writer) string {
	body := bootAlertBody(stage, err, logPath)
	started := time.Now()
	showErr := presentBootAlert(nativealert.Alert{Title: "Gormlin could not start", Body: body})
	waitMs := time.Since(started).Milliseconds() // how long the alert held the exit
	if showErr == nil {
		if log != nil {
			log.Info("boot alert shown", "module", "cli", "receipt", true, "stage", stage, "error_type", fmt.Sprintf("%T", err), "wait_ms", waitMs)
		}
		return "shown"
	}
	cause := "native_alert_failed"
	if errors.Is(showErr, nativealert.ErrNoAlertTool) {
		cause = "no_alert_tool"
	}
	if log != nil {
		log.Warn("boot alert unavailable", "effect", "boot_failure_shown_only_in_logs_and_stderr", "module", "cli", "stage", stage, "cause", cause, "wait_ms", waitMs)
	}
	if stderr != nil {
		fmt.Fprintf(stderr, "gormlin: boot alert unavailable cause=%s\n", cause)
	}
	return cause
}

type bootAlertLogger interface {
	Info(string, ...any)
	Warn(string, ...any)
}

func bootAlertBody(stage string, err error, logPath string) string {
	body := alertStage(stage) + "\n" + safeAlertCause(err)
	if info, statErr := os.Stat(logPath); logPath != "" && statErr == nil && info.Mode().IsRegular() {
		body += "\nLog: " + logPath
	}
	return body
}
