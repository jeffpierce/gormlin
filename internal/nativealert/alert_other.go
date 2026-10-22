//go:build !windows && !darwin

package nativealert

import (
	"os/exec"
)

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
	if err := exec.Command(tool.Path, args...).Run(); err != nil {
		return ErrDisplay
	}
	return nil
}
