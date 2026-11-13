package bridge

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// shellPointerDownEvent is the shell reporting a trusted pointer press in the
// application's own controls. Only the Linux shell sends it: a page there keeps
// X keyboard focus until the host moves it (frontend useShellPointerClaim.ts).
const shellPointerDownEvent = "shell.pointer.down"

// ShellPointerDownHandler takes the keyboard from a page for the application's
// controls. received is when the report reached the host, so a page the host
// focused after that moment keeps the keyboard.
type ShellPointerDownHandler func(ctx context.Context, received time.Time)

// routeShellPointerDown hands the press to the browser on the diagnostic lane;
// the press itself is not logged here, the handler logs what it decided.
func (r *Router) routeShellPointerDown(env Envelope, event seam.UIEvent, deps Deps, received time.Time, log *slog.Logger) {
	if event.Surface != "shell" || event.Level != seam.UIEventDebug || len(event.Fields) != 0 {
		log.Warn("UI event rejected", "module", string(seam.ModuleUIEvents), "effect", "the_page_keeps_the_keyboard",
			"cause_type", "ui_event_invalid:shell_pointer_down")
		r.replyError(env, seam.CodeProtocolUnqualified, "invalid shell pointer report", log)
		return
	}
	if deps.ShellPointerDown == nil {
		// Startup composition: no page exists yet that could hold the keyboard.
		log.Debug("shell pointer report not routed", "module", string(seam.ModuleUIEvents), "cause", "browser_not_composed")
		r.replyUIEvent(env)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		deps.ShellPointerDown(ctx, received)
		r.replyUIEvent(env)
	})
	if !ok {
		log.Warn("UI event refused", "module", string(seam.ModuleUIEvents), "effect", "the_page_keeps_the_keyboard",
			"event", shellPointerDownEvent, "cause", "diagnostic_lane_rejected")
		r.replyRejection(env, rejection, log)
	}
}
