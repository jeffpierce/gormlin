package bridge

// route_browser_extensions.go -- gormlin.browser.extensions.v1, the Browser
// toolbar's Extensions panel. One command schema carries the five operations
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

const SchemaBrowserExtensions = "gormlin.browser.extensions.v1"

const (
	BrowserExtensionsList        = "list"
	BrowserExtensionsPickFolder  = "pick_folder"
	BrowserExtensionsInstall     = "install"
	BrowserExtensionsSetEnabled  = "set_enabled"
	BrowserExtensionsRemove      = "remove"
	BrowserExtensionsOpenOptions = "open_options"
)

// browserExtensionsPickDeadline bounds one folder chooser opening; an operator
// browsing is slow, a dialog nobody answers still ends.
const browserExtensionsPickDeadline = 10 * time.Minute

// BrowserExtensionFolderPickHandler opens the native folder chooser and returns
// the folder the operator chose, or cancelled true when they dismissed it.
type BrowserExtensionFolderPickHandler func(context.Context) (folder string, cancelled bool, err error)

type browserExtensionsCommand struct {
	Action  string `json:"action"`
	Folder  string `json:"folder,omitempty"`
	ID      string `json:"id,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type browserExtensionsListReply struct {
	Action     string                  `json:"action"`
	Extensions []seam.BrowserExtension `json:"extensions"`
}

type browserExtensionsDoneReply struct {
	Action    string                 `json:"action"`
	Extension *seam.BrowserExtension `json:"extension,omitempty"`
	Folder    string                 `json:"folder,omitempty"`
	Cancelled bool                   `json:"cancelled,omitempty"`
}

func registerBrowserExtensionSchemas(table map[Kind]map[string]struct{}) {
	table[KindCommand][SchemaBrowserExtensions] = struct{}{}
	table[KindReply][SchemaBrowserExtensions] = struct{}{}
	table[KindEvent][SchemaBrowserExtensions] = struct{}{}
}

func (r *Router) routeBrowserExtensions(env Envelope, deps Deps, log *slog.Logger) {
	var cmd browserExtensionsCommand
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
	case BrowserExtensionsRemove, BrowserExtensionsOpenOptions:
		if cmd.ID == "" {
			need = "id"
		}
	default:
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "unknown browser extensions action: "+cmd.Action, seam.RefusalUnknownAction, log)
		return
	}
	if need != "" {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "browser extensions "+cmd.Action+" requires "+need, seam.RefusalMissingCoordinates, log)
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
	// Every action can wait up to 20 s for Chrome's extension page, and the lanes
	// are serial: a queued action held every chat and status read behind it until
	// the UI timed them out (Mac, 2026-11-02). They run beside the lanes instead,
	// one control page at a time (extEnsure's semaphore in internal/browser/cef).
	lane := seam.LaneCommand
	if cmd.Action == BrowserExtensionsList {
		lane = seam.LaneDiagnostic
	}
	if ok, rej := deps.Lanes.SubmitRecovery(lane, env.CorrelationID, run); !ok {
		r.replyRejection(env, rej, log)
	}
}

func (r *Router) runBrowserExtensions(ctx context.Context, env Envelope, deps Deps, cmd browserExtensionsCommand, log *slog.Logger) {
	authority := deps.BrowserExtensions
	started := time.Now()
	done := browserExtensionsDoneReply{Action: cmd.Action}
	var err error
	switch cmd.Action {
	case BrowserExtensionsList:
		var list []seam.BrowserExtension
		if list, err = authority.ListExtensions(ctx); err == nil {
			if list == nil {
				list = []seam.BrowserExtension{}
			}
			r.replyBrowserExtensions(env, browserExtensionsListReply{Action: cmd.Action, Extensions: list}, cmd, started, log)
			return
		}
	case BrowserExtensionsPickFolder:
		pickCtx, cancel := context.WithTimeout(ctx, browserExtensionsPickDeadline)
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
		err = authority.RemoveExtension(ctx, cmd.ID)
	case BrowserExtensionsOpenOptions:
		err = authority.OpenExtensionOptions(ctx, cmd.ID)
	}
	if err != nil {
		logRefusalContext(log, "bridge: browser extensions refused", err, seam.CodeRouteUnavailable,
			"action", cmd.Action, "extension_id", cmd.ID, "duration_ms", time.Since(started).Milliseconds(), "error", err.Error())
		r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
		return
	}
	r.replyBrowserExtensions(env, done, cmd, started, log)
}

func (r *Router) replyBrowserExtensions(env Envelope, reply any, cmd browserExtensionsCommand, started time.Time, log *slog.Logger) {
	attrs := []any{"schema", SchemaBrowserExtensions, "action", cmd.Action, "extension_id", cmd.ID,
		"duration_ms", time.Since(started).Milliseconds()}
	if cmd.Action != BrowserExtensionsList && cmd.Action != BrowserExtensionsPickFolder {
		attrs = append(attrs, "folder", cmd.Folder, "receipt", true)
	}
	log.Info("bridge: reply", attrs...)
	kind, out := Outbound(KindReply, SchemaBrowserExtensions, env.CorrelationID, reply)
	r.post(kind, out, env.CorrelationID)
}
