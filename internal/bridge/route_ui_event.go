package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var uiCredentialValue = regexp.MustCompile(`(?i)(bearer\s+\S+|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,})`)
var uiEventName = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)
var imageObjectDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)
var uiSensitiveField = regexp.MustCompile(`(?i)(token|secret|password|credential|authorization|api[_-]?key|cookie)`)

func (r *Router) routeUIEvent(env Envelope, deps Deps, log *slog.Logger) {
	received := time.Now()
	var event seam.UIEvent
	if err := json.Unmarshal(env.Payload, &event); err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "invalid UI event payload", log)
		return
	}
	field := validateUIEvent(event)
	if field != "" {
		log.Warn("UI event rejected", "module", string(seam.ModuleUIEvents), "cause_type", "ui_event_invalid:"+field)
		r.replyError(env, seam.CodeProtocolUnqualified, "invalid UI event field: "+field, log)
		return
	}
	if deps.Endpoint == nil {
		// Without this line every UI receipt vanished silently (rc.2 witness, 2026-10-22).
		log.Warn("UI event refused", "module", string(seam.ModuleUIEvents), "event", scrubUIValue(event.Event),
			"cause", "trusted_surface_identity_unavailable", "endpoint_present", deps.Endpoint != nil)
		r.replyError(env, seam.CodeRouteUnavailable, "trusted surface identity is unavailable", log)
		return
	}
	if event.Event == shellPointerDownEvent {
		r.routeShellPointerDown(env, event, deps, received, log)
		return
	}
	if event.Event == chatFirstPaintEvent {
		r.routeChatFirstPaint(env, event, deps, log)
		return
	}
	imageFailure, validImageFailure := imageNotPresentedReport(event)
	var focusObservation *ShellFocusDOMObservation
	focusDebugSelected := false
	if event.Event == shellFocusObservationEvent {
		parsed, err := readShellFocusDOMObservation(event)
		if err != nil {
			r.replyError(env, seam.CodeProtocolUnqualified, "invalid shell focus observation", log)
			return
		}
		if deps.ShellFocusObservation == nil {
			r.replyError(env, seam.CodeRouteUnavailable, "native shell focus observation is unavailable", log)
			return
		}
		focusObservation = &parsed
		focusDebugSelected = deps.ShellFocusDebugEnabled != nil && deps.ShellFocusDebugEnabled()
	}
	principal := string(deps.Endpoint.PrincipalID)
	attrs := uiEventAttrs(event) // principal_id and surface ride on uiLog below
	if focusObservation == nil {
		log.Info("UI event accepted", "module", string(seam.ModuleUIEvents), "lane", seam.LaneDiagnostic)
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		if focusObservation != nil {
			if focusDebugSelected {
				r.observeShellFocus(ctx, env, principal, *focusObservation, deps.ShellFocusObservation)
			}
			r.replyUIEvent(env)
			return
		}
		if validImageFailure && deps.ImageNotPresented != nil {
			var queued bool
			var queueErr error
			owner, ownsAttachments := deps.Conversations.(sendAttachmentOwner)
			if !ownsAttachments {
				queueErr = fmt.Errorf("current conversation attachment owner is unavailable")
			} else {
				coordinate, err := owner.CurrentSendAttachment(ctx, *deps.Endpoint, seam.OpaqueID(event.ConversationID))
				if err != nil {
					queueErr = err
				} else {
					queued, queueErr = deps.ImageNotPresented(ctx, coordinate, imageFailure.note, imageFailure.digest, imageFailure.cause)
				}
			}
			warnAttrs := append(uiEventAttrs(event), "receipt", true, "host_note_queued", queued)
			if queueErr != nil {
				warnAttrs = append(warnAttrs, "host_note_queue_cause", scrubUIValue(queueErr.Error()))
			}
			log.With("module", string(seam.ModuleUIEvents), "principal_id", principal, "surface", string(event.Surface)).WarnContext(ctx,
				scrubUIValue(event.Event), warnAttrs...)
			if queueErr == nil && queued {
				log.Info("chat image failure note queued", "module", string(seam.ModuleUIEvents), "conversation_id", event.ConversationID,
					"object_digest", imageFailure.digest, "source", imageFailure.source, "cause", imageFailure.cause)
			}
			r.replyUIEvent(env)
			return
		}
		uiModule := seam.ModuleUIEvents
		if strings.HasPrefix(event.Event, "state.push.") {
			uiModule = seam.ModulePoll // the page reporting a push gap belongs with the pushes it concerns
		}
		uiLog := log.With("module", string(uiModule), "principal_id", principal, "surface", string(event.Surface))
		if event.OperationID != "" {
			uiLog = uiLog.With("op_id", event.OperationID)
		}
		level := map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}[string(event.Level)]
		if level >= slog.LevelInfo {
			// Operator-surface events at info and above are operation receipts
			// (composer.access_tier.set, shell.context_menu.command, send no-ack…).
			// Without receipt=true the log floor drops them unless --debug=ui.events.
			attrs = append(attrs, "receipt", true)
		}
		uiLog.Log(ctx, level, scrubUIValue(event.Event), attrs...)
		r.replyUIEvent(env)
	})
	if !ok {
		log.Warn("UI event refused", "module", string(seam.ModuleUIEvents), "event", scrubUIValue(event.Event),
			"cause", "diagnostic_lane_rejected")
		r.replyRejection(env, rejection, log)
	}
}

type imageNotPresented struct{ digest, source, cause, note string }

func imageNotPresentedReport(event seam.UIEvent) (imageNotPresented, bool) {
	if event.Event != "chat.image.not_presented" || event.Level != seam.UIEventWarn || event.Surface != seam.UISurfaceChat || event.ConversationID == "" {
		return imageNotPresented{}, false
	}
	get := func(key string) string { value, _ := event.Fields[key].(string); return value }
	digest, source, cause := get("object_digest"), get("source"), scrubUIValue(event.Cause)
	size, sizeOK := event.Fields["size_bytes"].(float64)
	if len(digest) != 64 || !imageObjectDigest.MatchString(digest) || cause == "" ||
		(sizeOK && (size < 0 || size != float64(int64(size)))) || (!sizeOK && event.Fields["size_bytes"] != nil) {
		return imageNotPresented{}, false
	}
	if source != "child_result" && source != "generated" && source != "tool" {
		return imageNotPresented{}, false
	}
	where := "desktop"
	if kind := get("surface_kind"); kind == "phone" {
		where = "phone"
	}
	return imageNotPresented{digest: digest, source: source, cause: cause,
		note: fmt.Sprintf("Host: the operator did not see image %s (%s) on %s: %s", digest[:12], source, where, cause)}, true
}

// chatFirstPaintEvent is emitted by the chat view after the open conversation's
// newest messages are committed and painted. It releases the browser's startup
// gate, so it is handled here, on the request goroutine, and never queued
// behind the diagnostic lane.
const chatFirstPaintEvent = "chat.first_paint"

func (r *Router) routeChatFirstPaint(env Envelope, event seam.UIEvent, deps Deps, log *slog.Logger) {
	attrs := append([]any{"module", string(seam.ModuleUIEvents), "principal_id", string(deps.Endpoint.PrincipalID),
		"surface", string(event.Surface), "endpoint_id", string(deps.Endpoint.EndpointID),
		"hook_wired", deps.ChatFirstPaint != nil, "receipt", true}, uiEventAttrs(event)...)
	log.Info("chat first paint observed", attrs...)
	if deps.ChatFirstPaint != nil {
		fields := make(map[string]any, len(event.Fields))
		for key, value := range event.Fields {
			if !uiSensitiveField.MatchString(key) {
				fields[key] = value
			}
		}
		deps.ChatFirstPaint(seam.OpaqueID(event.ConversationID), fields)
	}
	r.replyUIEvent(env)
}

func (r *Router) observeShellFocus(ctx context.Context, env Envelope, principal string,
	dom ShellFocusDOMObservation, observe ShellFocusObservationHandler) {
	logger := r.log.With("module", string(seam.ModuleShell), "correlation_id", env.CorrelationID,
		"principal_id", principal, "surface", "shell")
	if !logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	attrs := []any{"observation_id", dom.ObservationID, "point", dom.Point,
		"pointer_type", dom.PointerType, "dom_document_has_focus", dom.DocumentFocus,
		"dom_active_element_category", dom.ActiveElement, "dom_event_trusted", dom.EventTrusted,
		"dom_settled", dom.Settled}
	native, err := observe(ctx, dom)
	if err != nil {
		attrs = append(attrs, "native_readback", "failed", "cause_type", fmt.Sprintf("%T", err))
	} else {
		attrs = append(attrs, "native_readback", native.Readback, "host_foreground", native.Foreground,
			"focused_hwnd_class", native.FocusedWindow, "content_focused", native.ContentFocused,
			"shell_view_focused", native.ShellViewFocused)
	}
	logger.DebugContext(ctx, "shell focus observation", attrs...)
}

func (r *Router) replyUIEvent(env Envelope) {
	kind, payload := OutboundWire(KindReply, SchemaUIEvent, env.CorrelationID, seam.UIEventAck{})
	r.post(kind, payload, env.CorrelationID)
}

func validateUIEvent(event seam.UIEvent) string {
	if event.Level != seam.UIEventDebug && event.Level != seam.UIEventInfo && event.Level != seam.UIEventWarn && event.Level != seam.UIEventError {
		return "level"
	}
	if !uiEventName.MatchString(event.Event) {
		return "event"
	}
	if event.Surface != "" && !strings.Contains("|chat|board|jobs|teams|browser|admin|shell|onboarding|", "|"+string(event.Surface)+"|") {
		return "surface"
	}
	if len(event.OperationID) > 128 {
		return "operation_id"
	}
	if len(event.ConversationID) > 128 {
		return "conversation_id"
	}
	if len(event.Cause) > 512 {
		return "cause"
	}
	if len(event.Fields) > 16 {
		return "fields"
	}
	for key, value := range event.Fields {
		if key == "" || len(key) > 64 {
			return "fields.key"
		}
		if _, ok := value.(string); ok {
			continue
		}
		if _, ok := value.(float64); ok {
			continue
		}
		if _, ok := value.(bool); ok {
			continue
		}
		if value == nil {
			continue
		}
		return "fields.value"
	}
	return ""
}

func uiEventAttrs(event seam.UIEvent) []any {
	attrs := []any{"event", scrubUIValue(event.Event)}
	if event.Cause != "" {
		attrs = append(attrs, "cause", scrubUIValue(event.Cause))
	}
	if event.ConversationID != "" {
		attrs = append(attrs, "conversation_id", event.ConversationID)
	}
	for key, value := range event.Fields {
		menuToken := (event.Event == "shell.context_menu.command" ||
			event.Event == "shell.context_menu.surface.post") &&
			key == "token" && isContextMenuToken(value)
		if uiSensitiveField.MatchString(key) && !menuToken {
			continue
		}
		attrs = append(attrs, "ui."+key, scrubUIValue(fmt.Sprint(value)))
	}
	return attrs
}

func isContextMenuToken(value any) bool {
	number, ok := value.(float64)
	return ok && number >= 1 && number <= 2147483647 && number == float64(int64(number))
}

func scrubUIValue(value string) string {
	return uiCredentialValue.ReplaceAllString(value, "[REDACTED]")
}
