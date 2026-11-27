package bridge

// route_browser_extensions.go -- gormlin.browser.extensions.v1, the Browser
// toolbar's Extensions panel. One command schema carries the operations
// plus the folder chooser; the host answers each with one reply and pushes the
// full list as an event after every change Chrome reports (see
// browser_extensions_push.go). Chrome's profile is the one record of what is
// installed, so every list the page sees comes from the authority.

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaBrowserExtensions = seam.SchemaBrowserExtensions

// browserExtensionsPickDeadline bounds one folder chooser opening; an operator
// browsing is slow, a dialog nobody answers still ends.
const browserExtensionsPickDeadline = 10 * time.Minute

// BrowserExtensionFolderPickHandler opens the native folder chooser and returns
// the folder the operator chose, or cancelled true when they dismissed it.
type BrowserExtensionFolderPickHandler func(context.Context) (folder string, cancelled bool, err error)

type (
	BrowserExtensionsAction    = seam.BrowserExtensionsAction
	BrowserExtensionsCommand   = seam.BrowserExtensionsCommand
	BrowserExtensionsListReply = seam.BrowserExtensionsListReply
	BrowserExtensionsDoneReply = seam.BrowserExtensionsDoneReply
)

func registerBrowserExtensionSchemas(table map[Kind]map[string]struct{}) {
	table[KindCommand][SchemaBrowserExtensions] = struct{}{}
	table[KindReply][SchemaBrowserExtensions] = struct{}{}
	table[KindEvent][SchemaBrowserExtensions] = struct{}{}
}

func (r *Router) routeBrowserExtensions(env Envelope, deps Deps, log *slog.Logger) {
	var cmd BrowserExtensionsCommand
	if err := json.Unmarshal(env.Payload, &cmd); err != nil {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "malformed browser extensions payload: "+err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	need := ""
	switch cmd.Action {
	case BrowserExtensionsList, BrowserExtensionsPickFolder:
	case BrowserExtensionsInstall:
		if cmd.Folder == "" {
			need = "folder"
		}
	case BrowserExtensionsSetEnabled:
		if cmd.ID == "" || cmd.Enabled == nil {
			need = "id and enabled"
		}
	case BrowserExtensionsRemove, BrowserExtensionsOpenOptions, BrowserExtensionsOpenPopup:
		if cmd.ID == "" {
			need = "id"
		}
	default:
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "unknown browser extensions action: "+string(cmd.Action), seam.RefusalUnknownAction, log)
		return
	}
	if need != "" {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "browser extensions "+string(cmd.Action)+" requires "+need, seam.RefusalMissingCoordinates, log)
		return
	}
	if deps.BrowserExtensions == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "The browser extension system is not connected.", seam.RefusalCapabilityNotWired, log)
		return
	}
	if cmd.Action == BrowserExtensionsPickFolder && deps.BrowserExtensionFolderPick == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "The extension folder chooser is not connected.", seam.RefusalCapabilityNotWired, log)
		return
	}
	run := func(ctx context.Context) { r.runBrowserExtensions(ctx, env, deps, cmd, log) }
	var ok bool
	var rej *seam.Rejection
	switch cmd.Action {
	case BrowserExtensionsList:
		ok, rej = deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, run)
	case BrowserExtensionsPickFolder:
		ok, rej = deps.Lanes.SubmitRecoveryRequest(seam.LaneCommand, env, run)
	default:
		ok, rej = deps.Lanes.SubmitRequest(seam.LaneCommand, env, run)
	}
	if !ok {
		r.replyRejection(env, rej, log)
	}
}

func (r *Router) runBrowserExtensions(ctx context.Context, env Envelope, deps Deps, cmd BrowserExtensionsCommand, log *slog.Logger) {
	authority := deps.BrowserExtensions
	started := time.Now()
	done := BrowserExtensionsDoneReply{Action: cmd.Action}
	var err error
	switch cmd.Action {
	case BrowserExtensionsList:
		var list []seam.BrowserExtension
		if list, err = authority.ListExtensions(ctx); err == nil {
			if list == nil {
				list = []seam.BrowserExtension{}
			}
			r.replyBrowserExtensions(env, BrowserExtensionsListReply{Action: cmd.Action, Extensions: list}, cmd, started, log)
			return
		}
	case BrowserExtensionsPickFolder:
		pickCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		done.Folder, done.Cancelled, err = deps.BrowserExtensionFolderPick(pickCtx)
	case BrowserExtensionsInstall:
		var installed seam.BrowserExtension
		if installed, err = authority.InstallExtensionFolder(ctx, cmd.Folder); err == nil {
			done.Extension = &installed
		}
	case BrowserExtensionsSetEnabled:
		var changed seam.BrowserExtension
		if changed, err = authority.SetExtensionEnabled(ctx, cmd.ID, *cmd.Enabled); err == nil {
			done.Extension = &changed
		}
	case BrowserExtensionsRemove:
		done.Cancelled, err = authority.RemoveExtension(ctx, cmd.ID)
	case BrowserExtensionsOpenOptions:
		err = authority.OpenExtensionOptions(ctx, cmd.ID)
	case BrowserExtensionsOpenPopup:
		err = authority.OpenExtensionPopup(ctx, cmd.ID)
	}
	if err != nil {
		attrs := []any{"action", cmd.Action, "extension_id", cmd.ID, "duration_ms", time.Since(started).Milliseconds(), "error", err.Error()}
		if cmd.Action == BrowserExtensionsRemove {
			log.Warn("bridge: browser extensions refused", append(attrs, "module", string(seam.ModuleBridge), "receipt", true,
				"correlation_id", env.CorrelationID, "code", typedCode(err, seam.CodeRouteUnavailable))...)
		} else {
			logRefusalContext(log, "bridge: browser extensions refused", err, seam.CodeRouteUnavailable, attrs...)
		}
		r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
		return
	}
	r.replyBrowserExtensions(env, done, cmd, started, log)
}

func (r *Router) replyBrowserExtensions(env Envelope, reply any, cmd BrowserExtensionsCommand, started time.Time, log *slog.Logger) {
	attrs := []any{"schema", SchemaBrowserExtensions, "action", cmd.Action, "extension_id", cmd.ID,
		"duration_ms", time.Since(started).Milliseconds()}
	if cmd.Action != BrowserExtensionsList && cmd.Action != BrowserExtensionsPickFolder {
		attrs = append(attrs, "folder", cmd.Folder, "receipt", true)
	}
	log.Info("bridge: reply", attrs...)
	kind, out := OutboundWire(KindReply, SchemaBrowserExtensions, env.CorrelationID, reply)
	r.post(kind, out, env.CorrelationID)
}
