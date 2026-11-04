//go:build windows || darwin

package shell

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TrayStatusSource reports the same counts the top bar shows: work running
// and items waiting for the operator.
type TrayStatusSource func(ctx context.Context) (working, waiting int, err error)

const (
	// trayPollInterval is the coalescing bound: the tray reads its source and
	// updates the icon at most once per interval.
	trayPollInterval = time.Second
	trayReadTimeout  = 800 * time.Millisecond
	trayTipLimit     = 127
)

func trayStatusText(working, waiting int) string {
	var parts []string
	if working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", working))
	}
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting for you", waiting))
	}
	if len(parts) == 0 {
		return "Gormlin: idle"
	}
	return "Gormlin: " + strings.Join(parts, ", ")
}

// pollTrayStatus reads the source every trayPollInterval until stop closes and
// hands changed text to publish. A failed read is shown as such and logged
// once per change, not once per second.
func pollTrayStatus(stop <-chan struct{}, source func() TrayStatusSource, publish func(string)) {
	ticker := time.NewTicker(trayPollInterval)
	defer ticker.Stop()
	last := ""
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}
		src := source()
		if src == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), trayReadTimeout)
		working, waiting, err := src(ctx)
		cancel()
		text := ""
		if err != nil {
			text = "Gormlin: status unavailable"
			if text != last {
				slog.Warn("shell.tray.status_unavailable", "effect", "tray_tooltip_stale", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
		} else {
			text = trayStatusText(working, waiting)
		}
		if text == last {
			continue
		}
		slog.Info("shell.tray.status", seam.LogKeyModule, string(seam.ModuleShell),
			"working", working, "waiting", waiting, "text", text, "previous", last)
		last = text
		publish(text)
	}
}
