package bridge

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaBrowserSecureText is the shell's report that it painted one browser
// state post (BrowserStateEvent.SecureTextSeq) with no secure page's dialog
// text left on screen. The window stays out of screen capture until then.
const SchemaBrowserSecureText = "gormlin.browser.secure_text.v1"

// SecureTextEvent is one decoded gormlin.browser.secure_text.v1 payload.
type SecureTextEvent struct {
	Seq uint64 `json:"seq"`
}

// SecureTextHandler consumes the shell's report.
type SecureTextHandler func(seq uint64)

// routeSecureText handles one gormlin.browser.secure_text.v1 event. Like the
// rect event it is a fire-and-forget report with no reply and no lane: its
// whole effect is a counter compare and, at most, one capture-exclusion
// change started off the bridge.
func (r *Router) routeSecureText(env Envelope, deps Deps, log *slog.Logger) {
	var ev SecureTextEvent
	if err := json.Unmarshal(env.Payload, &ev); err != nil {
		log.Warn("bridge: browser.secure_text payload decode failed", "error_type", "payload_decode", "error", err.Error())
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed browser.secure_text payload: "+err.Error(), log)
		return
	}
	if deps.SecureTextRendered == nil {
		// Unwired: nothing releases the exclusion, so the window stays out
		// of screen capture.
		log.Debug("bridge: browser.secure_text unwired", "seq", ev.Seq)
		return
	}
	deps.SecureTextRendered(ev.Seq)
}
