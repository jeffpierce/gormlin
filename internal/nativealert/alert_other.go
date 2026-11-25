//go:build !windows && !darwin

package nativealert

import (
	"os/exec"
	"time"
)

// alertSettle is how long showNative watches a dialog tool it just started. A
// tool that cannot reach a display (no DISPLAY, a dead X server) exits inside
// it with an error, reported as ErrDisplay; one still running is on screen.
const alertSettle = time.Second

type DialogTool struct {
	Name string
	Path string
}

// ProbeDialogTool performs the shared bounded Linux dialog lookup. LX-05 can
// reuse this probe instead of maintaining a second executable-discovery path.
func ProbeDialogTool() (DialogTool, error) {
	for _, name := range []string{"zenity", "kdialog", "xmessage"} {
		path, err := exec.LookPath(name)
		if err == nil {
			return DialogTool{Name: name, Path: path}, nil
		}
	}
	return DialogTool{}, ErrNoAlertTool
}

// showNative starts the dialog tool and returns once it is on screen, not when
// it is dismissed. The dialog is its own process and stays up after Gormlin
// exits, so a failed boot ends at once instead of waiting on a window nobody
// may be watching (a headless X server, a remote session). Waiting for the
// dismissal held a failed boot open indefinitely.
func showNative(alert Alert) error {
	tool, err := ProbeDialogTool()
	if err != nil {
		return err
	}
	var args []string
	switch tool.Name {
	case "zenity":
		args = []string{"--error", "--title", alert.Title, "--text", alert.Body}
	case "kdialog":
		args = []string{"--error", alert.Body, "--title", alert.Title}
	default:
		args = []string{"-center", "-buttons", "Quit:0", "-title", alert.Title, alert.Body}
	}
	cmd := exec.Command(tool.Path, args...)
	if err := cmd.Start(); err != nil {
		return ErrDisplay
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // reaps the dialog if Gormlin outlives it
	select {
	case err := <-exited:
		if err != nil {
			return ErrDisplay
		}
		return nil
	case <-time.After(alertSettle):
		return nil
	}
}
