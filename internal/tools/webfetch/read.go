package webfetch

import (
	"context"
	"log/slog"
	"net/url"
	"time"

	"github.com/google/uuid"
)

// Read loads rawURL for another tool the way fetch_page does (same site rules,
// queue and limits, browser always closed) and returns what the opener's
// session extracted and the address it was read at. It keeps no snapshot.
func Read(ctx context.Context, opener Opener, check Egress, callID, rawURL string) (address, text string, err error) {
	return read(ctx, opener, sharedGate, check, callID, rawURL)
}

func read(ctx context.Context, opener Opener, g *gate, check Egress, callID, rawURL string) (address, text string, err error) {
	began, fetchID := time.Now(), uuid.NewString()
	t, err := parseURL(rawURL)
	if err != nil {
		return "", "", &failure{code: codeURL, message: err.Error()}
	}
	out, f := load(ctx, callID, fetchID, opener, g, check, request{target: t})
	if f == nil {
		f = pdfFailure(out.page)
	}
	if f != nil {
		logRefused(ctx, fetchID, t.Host, f, began)
		return "", "", f
	}
	slog.InfoContext(ctx, "web_fetch finished", "module", module, "fetch_id", fetchID, "host", t.Host, "final_host", hostOf(out.finalURL()), "outcome", "ok", "source", "tool_read",
		"http_status", out.httpStatus, "load_ms", out.loadMS, "extract_ms", out.extractMS, "duration_ms", time.Since(began).Milliseconds())
	return out.finalURL(), out.extract.Text, nil
}

func hostOf(address string) string {
	if u, err := url.Parse(address); err == nil {
		return u.Hostname()
	}
	return "unreadable"
}
