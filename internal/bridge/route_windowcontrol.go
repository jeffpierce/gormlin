package bridge

// route_windowcontrol.go -- w1-winroute: the gormlin.window.control.v1
// page->host command that lets the product's titlebar drive the native
// window (minimize/maximize/restore/close). Follows route_stagerect.go's
// shape: a small decoded payload, a handler callback closed over in Deps so
// this package stays free of an internal/shell import, and causal logging
// at each step of the command's life.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// WindowControlAction is one of the titlebar's window-state observations/actions.
// Declared as a plain string set (not an enum reused from internal/shell) so
// this package names its own wire vocabulary and never imports the shell
// package just to spell five words.
//
// WindowActionBeginMove is retained for a page-initiated drag request on the
// frameless Windows CEF window. CEF's native window owns the move loop.
const (
	WindowActionReadState = "read-state"
	WindowActionMinimize  = "minimize"
	WindowActionMaximize  = "maximize"
	WindowActionRestore   = "restore"
	WindowActionClose     = "close"
	WindowActionBeginMove = "begin-move"
)

// windowControlActions is the admitted action vocabulary for decode-time
// validation, kept as a set literal beside the constants above so adding a verb
// touches exactly one place. internal/bridge/route_startup.go's held gate
// validates against this same map, so the drag is available during a startup
// hold too — which held-startup-repair.v1.md:9 requires, since native window
// controls are in the held allowlist.
var windowControlActions = map[string]struct{}{
	WindowActionReadState: {},
	WindowActionMinimize:  {},
	WindowActionMaximize:  {},
	WindowActionRestore:   {},
	WindowActionClose:     {},
	WindowActionBeginMove: {},
}

// WindowControlEvent is one decoded gormlin.window.control.v1 command
// payload.
type WindowControlEvent struct {
	Action string `json:"action"`
}

// routeWindowControl handles one gormlin.window.control.v1 command. Admitted
// to the command lane like routeSend/routeCancel: it is a discrete,
// user-initiated action with a definite one-shot outcome the page waits on
// to update the titlebar's button state, unlike stage.rect's fire-and-forget
// per-frame geometry reports.
func (r *Router) routeWindowControl(env Envelope, deps Deps, log *slog.Logger) {
	var cmd WindowControlEvent
	if err := json.Unmarshal(env.Payload, &cmd); err != nil {
		log.Warn("bridge: window.control payload decode failed", "error_type", "payload_decode", "error", err.Error())
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed window.control payload: "+err.Error(), log)
		return
	}
	if _, known := windowControlActions[cmd.Action]; !known {
		log.Warn("bridge: window.control unknown action", "action", cmd.Action)
		r.replyError(env, seam.CodeProtocolUnqualified, "unknown window control action: "+cmd.Action, log)
		return
	}
	log.Info("bridge: window.control received", "action", cmd.Action)

	if deps.WindowControl == nil {
		log.Warn("bridge: window.control dropped; no handler wired")
		r.replyError(env, seam.CodeRouteUnavailable, "window control not wired", log)
		return
	}

	log.Info("bridge: route", "lane", seam.LaneCommand)
	ok, rej := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		log.Info("bridge: window.control attempted", "action", cmd.Action)
		observed, err := deps.WindowControl(cmd.Action)
		// Report what Windows returned, not what was asked: this log fires
		// whether or not the action succeeded, since dispatchWindowState
		// (internal/shell) always reads the HWND back after acting.
		log.Info("bridge: window.control observed", "action", cmd.Action, "observed_state", observed)
		if err != nil {
			log.Error("bridge: window.control failed", "action", cmd.Action, "observed_state", observed,
				"error_type", fmt.Sprintf("%T", err), "error", err.Error())
			r.replyError(env, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		if cmd.Action == WindowActionClose {
			// A confirmed close destroys the shell page and its reply channel.
			// The terminal receipt is the observed HWND state above, not an
			// impossible reply to a document that no longer exists.
			log.Info("bridge: window.control terminal", "action", cmd.Action, "observed_state", observed)
			return
		}
		kind, out := Outbound(KindReply, SchemaWindowControl, env.CorrelationID, map[string]any{
			"action":         cmd.Action,
			"observed_state": observed,
		})
		log.Info("bridge: reply", "schema", SchemaWindowControl)
		r.post(kind, out, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rej, log)
	}
}
