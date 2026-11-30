package openaicompat

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
)

var unitIDToken = regexp.MustCompile(` unit_id=([0-9a-f]+)`)

// Round 3 finding 1: a rate-limited attempt's event keeps the parsed wait
// (retry_after_ms), but the host's rate-limit header values stay on their own
// INFO line, as on main, tied to the attempt by its unit id, so they do not
// ride the failure event into Recent problems.
func TestRateLimitHeaderValuesStayOffTheFailureEvent(t *testing.T) {
	h := newHost(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "7")
		w.Header().Set("X-RateLimit-Remaining-Requests", "0")
		w.WriteHeader(429)
		_, _ = w.Write([]byte(`{"error":{"code":429,"message":"slow down"}}`))
	})
	a, logs := newAdapter(t, h, compatdialect.KindOpenRouter, "OpenRouter", "m", compatdialect.Dialect{}, false)
	_, _, _ = dispatch(a, true, 10)
	var event, headers string
	for _, line := range strings.Split(logs.String(), "\n") {
		switch {
		case strings.Contains(line, "unit_kind="+UnitKindAttempt):
			event = line
		case strings.Contains(line, `msg="openaicompat rate limit headers"`):
			headers = line
		}
	}
	if event == "" || headers == "" {
		t.Fatalf("missing attempt event or header line:\n%s", logs.String())
	}
	if strings.Contains(event, "ratelimit") || !strings.Contains(event, "retry_after_ms=7000") || strings.Contains(event, "level=INFO") {
		t.Fatalf("failure event = %s; want the parsed wait only", event)
	}
	ev, hd := unitIDToken.FindStringSubmatch(event), unitIDToken.FindStringSubmatch(headers)
	if !strings.Contains(headers, "level=INFO") || !strings.Contains(headers, "x-ratelimit-remaining-requests=0") ||
		ev == nil || hd == nil || ev[1] != hd[1] {
		t.Fatalf("header line = %s; want INFO, the value, and the attempt's unit id", headers)
	}
}
