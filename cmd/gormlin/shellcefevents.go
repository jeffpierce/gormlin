package main

import (
	"log/slog"
	"net/url"
	"sync"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
)

// The shell observes its own CEF load events even during a provider startup
// hold, before browserWiring consumes the shared Browser event channel.
// A dead UI renderer is handed to recovery, which reloads the shell document.
func observeCEFShell(host *cef.Host, handle cef.Handle, sh *shell.Shell, log *slog.Logger,
	recovery *shellRecovery, onContextMenu func(cef.Event)) (func(), error) {
	var mu sync.Mutex
	lastAddress := ""
	return host.ObserveShellEvents(handle, func(ev cef.Event) {
		if (ev.Kind >= cef.EventContextCopyImage && ev.Kind <= cef.EventContextCopyLinkAddress) ||
			ev.Kind == cef.EventShellContextMenuCommand || ev.Kind == cef.EventShellContextMenuNotice {
			if onContextMenu != nil {
				onContextMenu(ev)
			}
			return
		}
		mu.Lock()
		if ev.Kind == cef.EventAddress {
			lastAddress = ev.Address
		}
		address := lastAddress
		mu.Unlock()
		switch ev.Kind {
		case cef.EventLoadStart:
			sh.BeginCEFPageActivation()
		case cef.EventShellFocusRequested:
			log.Info("shell.cef.focus.requested", "module", string(seam.ModuleShell),
				"handle", handle, "reason", "window_activated_shell_visible")
		case cef.EventKeyboardReturn:
			// Window left or back with no page holding the keyboard (shim_window_return.c).
			log.Info("shell.keyboard.return", "module", string(seam.ModuleShell), "receipt", true,
				"handle", handle, "decision", ev.KeyboardReturn)
		case cef.EventLoadEnd:
			parsed, err := url.Parse(address)
			valid := err == nil && parsed.Scheme == "gormlin" && parsed.Host == "shell" &&
				parsed.Path == "/index.html" &&
				(ev.LoadEnd.Status == 200 || ev.LoadEnd.Status == 0 || ev.LoadEnd.Status == -1)
			log.Info("shell.cef.navigation.completed", "module", string(seam.ModuleShell),
				"receipt", true, "handle", handle, "url", shell.RedactNavigationURL(address),
				"status", ev.LoadEnd.Status, "shell_document", valid)
			if valid {
				sh.NotifyCEFNavigationCompleted(handle, address)
				// The activation callback runs on its own stream and can land before
				// a late load start; the finished load replays too (gormlin_bugs:469).
				sh.FlushCEFPageStateAfterLoad()
			}
		case cef.EventLoadError:
			// CEF aborts the navigation (-3) when an owned attachment download takes
			// over; that is the expected dispatch, not a failed load.
			if ev.LoadError.Code == -3 && cef.IsOwnedObjectDownloadIntent(ev.LoadError.URL) {
				log.Info("shell.cef.navigation.download_dispatched", "module", string(seam.ModuleShell),
					"receipt", true, "handle", handle, "cause", "owned_attachment",
					"result", "navigation_cancelled_for_download")
				return
			}
			log.Warn("shell.cef.navigation.failed", "effect", "window_page_failed_to_load", "module", string(seam.ModuleShell),
				"receipt", true, "handle", handle,
				"url", shell.RedactNavigationURL(ev.LoadError.URL), "code", ev.LoadError.Code)
		case cef.EventRenderGone:
			log.Warn("shell.cef.renderer.gone", "effect", "window_page_reloading", "cause", "renderer_process_gone", "module", string(seam.ModuleShell),
				"receipt", true, "handle", handle,
				"status", ev.RenderGone.StatusName())
			if recovery != nil {
				recovery.RendererGone(handle, ev.RenderGone)
			}
		}
	})
}
