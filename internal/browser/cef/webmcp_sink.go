//go:build windows || darwin || linux

package cef

// webmcp_sink.go -- the default WebMCP sink and the log helpers shared by the
// native exports. Never logged: page text, tool inputs or results, URL query
// strings. Types and causes that came from C are sanitized before logging.

import (
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func webmcpLog() *slog.Logger {
	if h := getActiveHost(); h != nil {
		return h.log
	}
	return slog.Default()
}

var webmcpModule = string(seam.ModuleBrowserWebMCP)

// webmcpSafeToken keeps a short lowercase identifier and replaces anything
// else with "other", so a page-supplied type or cause cannot put text in a log.
func webmcpSafeToken(s string) string {
	if s == "" || len(s) > 32 {
		return "other"
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') && !strings.ContainsRune("_:.+-", r) {
			return "other"
		}
	}
	return s
}

// logOnlyWebMCPSink is the sink until the host service sets one: it logs what
// arrived (bytes, never text) and drops it.
type logOnlyWebMCPSink struct{}

func (logOnlyWebMCPSink) PageMessage(msg seam.WebMCPPageMessage) {
	attrs := []any{"module", webmcpModule, "handle", msg.Handle, "browser_id", msg.Context.BrowserID,
		"context_id", msg.Context.ContextID, "type", webmcpSafeToken(msg.Type),
		"body_bytes", len(msg.Body), "url", webmcpRedactURL(msg.FrameURL),
		"sink", "default_drop"}
	if msg.Type == seam.WebMCPMsgHello {
		var hello seam.WebMCPPageHello
		if err := json.NewDecoder(strings.NewReader(msg.Body)).Decode(&hello); err == nil {
			attrs = append(attrs, "secure", hello.Secure)
		}
	}
	webmcpLog().Debug("webmcp.inbound", attrs...)
}

func (logOnlyWebMCPSink) Undeliverable(handle int32, target seam.BrowserReadContext, callID, cause string) {
	webmcpLog().Debug("webmcp.undeliverable", "module", webmcpModule, "handle", handle,
		"context_id", target.ContextID, "call_id", callID, "cause", webmcpSafeToken(cause),
		"sink", "default_drop")
}

func (logOnlyWebMCPSink) ContextReleased(handle int32, target seam.BrowserReadContext) {
	webmcpLog().Debug("webmcp.context.released", "module", webmcpModule, "handle", handle,
		"browser_id", target.BrowserID, "context_id", target.ContextID, "sink", "default_drop")
}

// webmcpRedactURL drops userinfo, query and fragment (internal/shell has the
// same rule but imports this package) and clips what is left to 256 bytes.
func webmcpRedactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<invalid-url>"
	}
	if u.Opaque != "" {
		return u.Scheme + ":<opaque-redacted>"
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	out := u.String()
	if len(out) > 256 {
		out = out[:256]
	}
	return out
}
