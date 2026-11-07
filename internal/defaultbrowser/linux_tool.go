//go:build linux

package defaultbrowser

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

// The tool is chosen up front from the declared desktop (XDG_CURRENT_DESKTOP),
// and the chosen tool's failure is the result: nothing falls back to the other.
//
// The table rests on /usr/bin/xdg-settings 1.1.3 (xdg-utils), read at source:
// detectDE() maps XDG_CURRENT_DESKTOP to DE, and dispatch_specific() runs
// get_browser_<DE> / set_browser_<DE> for default-web-browser. Distinct methods
// exist for kde (kdeglobals BrowserApplication + MIME), gnome (legacy gconf),
// gnome3 (also cinnamon, lxde, mate: MIME for http, https, about, unknown, with
// a read-back and rollback) and xfce (xfconf). generic, lxqt and enlightenment
// run set_browser_generic, which is only xdg-mime plus an unchangeable $BROWSER,
// and every other DE (deepin, flatpak, unrecognized) exits "operation impossible
// ... unknown desktop environment". Those go straight to xdg-mime.
// detectDE matches the whole variable; this table also matches each entry of a
// colon list ("ubuntu:GNOME"), as the Desktop Entry spec defines the variable.

const (
	toolSettings = "xdg-settings"
	toolMime     = "xdg-mime"
)

// desktopHasSettingsMethod reports whether xdg-settings has its own
// default-web-browser method for one XDG_CURRENT_DESKTOP entry.
func desktopHasSettingsMethod(entry string) bool {
	switch entry {
	case "Cinnamon", "X-Cinnamon", "KDE", "LXDE", "MATE", "XFCE":
		return true
	}
	return strings.HasPrefix(entry, "GNOME")
}

// chooseTool returns the declared desktop (as written, "" when unset) and the
// one tool this process will use for the default browser.
func chooseTool() (desktop, tool string) {
	desktop = os.Getenv("XDG_CURRENT_DESKTOP")
	for _, entry := range strings.Split(desktop, ":") {
		if desktopHasSettingsMethod(entry) {
			return desktop, toolSettings
		}
	}
	return desktop, toolMime
}

func readVia(ctx context.Context, tool string) (string, error) {
	if tool == toolSettings {
		return run(ctx, toolSettings, "get", "default-web-browser")
	}
	return run(ctx, toolMime, "query", "default", "x-scheme-handler/https")
}

func setVia(ctx context.Context, tool string) error {
	if tool == toolSettings {
		_, err := runWithin(ctx, setDeadline, toolSettings, "set", "default-web-browser", desktopID())
		return err
	}
	_, err := runWithin(ctx, setDeadline, toolMime, append([]string{"default", desktopID()}, browserMIME...)...)
	return err
}

// logTool records the route decision and the chosen tool's observed result.
func logTool(ctx context.Context, op, desktop, tool string, err error, result string) {
	level, cause := slog.LevelInfo, ""
	if err != nil {
		level, cause = slog.LevelWarn, err.Error()
	}
	slog.Default().Log(ctx, level, "default browser "+op, "module", "browser", "receipt", true,
		"desktop", desktop, "via", tool, "result", result, "error", cause)
}
