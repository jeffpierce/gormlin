package webmcp

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Dot (bb944b1): a call that ends because its body was undeliverable, or
// because the page flooded it, is reported once, by the call's own tool event.
// The service hands the call its terminal failure, with the cause, and writes
// no alert of its own.
func TestCallEndsWithoutAServiceAlert(t *testing.T) {
	target := seam.BrowserReadContext{ContextID: "ctx-1"}
	for _, tc := range []struct {
		name, cause, detail string
		end                 func(*Service, *call)
	}{
		{"undeliverable", seam.WebMCPCauseUndeliverable + seam.WebMCPUndeliverableStale, "", func(s *Service, c *call) {
			s.Undeliverable(5, target, c.id, seam.WebMCPUndeliverableStale)
		}},
		{"events full", seam.WebMCPCauseDegraded, "the page sent too many messages for one call", func(s *Service, c *call) {
			s.mu.Lock()
			s.deliverLocked(c, callEvent{})
			s.mu.Unlock()
		}},
	} {
		var logs bytes.Buffer
		s, _ := probeService()
		s.log = slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
		c := &call{id: "call-1", handle: 5, context: target, events: make(chan callEvent), term: make(chan *seam.WebMCPError, 1)}
		s.calls[c.id], s.byTab[c.handle] = c, c
		tc.end(s, c)
		select {
		case err := <-c.term:
			if err.Code != seam.CodeWebMCPContextGone && err.Code != seam.CodeWebMCPUnavailable || err.Cause != tc.cause || err.Detail != tc.detail {
				t.Errorf("%s: terminal = %+v", tc.name, err)
			}
		default:
			t.Fatalf("%s: the call was not ended", tc.name)
		}
		if strings.Contains(logs.String(), `"level":"WARN"`) || strings.Contains(logs.String(), `"level":"ERROR"`) {
			t.Errorf("%s: the service alerted for a cause the call's event reports: %s", tc.name, logs.String())
		}
	}
}
