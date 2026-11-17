//go:build windows || darwin

package shell

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// TrayStatusSource reports the same counts the top bar shows: work running
// and items waiting for the operator.
type TrayStatusSource func(ctx context.Context) (working, waiting int, err error)

const (
	// trayGap is the coalescing bound: while work keeps changing, the tray
	// reads its source and updates the icon at most once per gap.
	trayGap         = time.Second
	trayReadTimeout = 800 * time.Millisecond
	trayTipLimit    = 127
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

// followTrayStatus reads the source once it is set and again each time wake is
// raised (the work counts changed: TrayStatusChanged), until stop closes, and
// hands changed text to publish. A failed read is shown as such and logged
// once per change.
func followTrayStatus(stop <-chan struct{}, wake <-chan struct{}, source func() TrayStatusSource, publish func(string)) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-stop
		cancel()
	}()
	slog.Info("shell.tray.status_follow", seam.LogKeyModule, string(seam.ModuleShell), "receipt", true, "wakes_on", "work count change")
	last := ""
	statewatch.Loop{Wake: wake, Gap: trayGap, Pass: func(time.Time) time.Time {
		src := source()
		if src == nil || ctx.Err() != nil {
			return time.Time{}
		}
		readCtx, cancelRead := context.WithTimeout(ctx, trayReadTimeout)
		working, waiting, err := src(readCtx)
		cancelRead()
		text := ""
		if err != nil {
			text = "Gormlin: status unavailable"
			if text != last {
				slog.Warn("shell.tray.status_unavailable", "effect", "tray_tooltip_stale", seam.LogKeyModule, string(seam.ModuleShell), "cause", err)
			}
		} else {
			text = trayStatusText(working, waiting)
		}
		if text != last {
			slog.Info("shell.tray.status", seam.LogKeyModule, string(seam.ModuleShell),
				"working", working, "waiting", waiting, "text", text, "previous", last)
			last = text
			publish(text)
		}
		return time.Time{}
	}}.Run(ctx)
}
