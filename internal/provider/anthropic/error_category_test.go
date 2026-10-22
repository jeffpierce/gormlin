package anthropic

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCapture429OnlyPublishesQualifiedCategory(t *testing.T) {
	for _, tc := range []struct {
		name, body, retryAfter, want string
	}{
		{"spend cap", `{"error":{"type":"rate_limit_error","message":"secret prompt","details":{"error_code":"enforced_spend_limit_reached"}}}`, "", "enforced_spend_limit_reached"},
		{"temporary limit", `{"error":{"type":"rate_limit_error","message":"secret prompt"}}`, "2", "rate_limit_error"},
		{"missing cause", `{"error":{"type":"rate_limit_error","message":"secret prompt"}}`, "", ""},
		{"contradictory header", `{"error":{"type":"rate_limit_error","details":{"error_code":"enforced_spend_limit_reached"}}}`, "2", ""},
		{"unknown detail", `{"error":{"type":"rate_limit_error","details":{"error_code":"other"}}}`, "2", ""},
		{"wrong error type", `{"error":{"type":"api_error"}}`, "2", ""},
		{"truncated body", `{"error":{"type":"rate_limit_error"`, "2", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(tc.body))}
			if tc.retryAfter != "" {
				resp.Header.Set("Retry-After", tc.retryAfter)
			}
			ev, err := captureNon2xx(resp)
			if err == nil || ev.ProviderErrorCode != tc.want {
				t.Fatalf("category = %q, err = %v; want %q", ev.ProviderErrorCode, err, tc.want)
			}
			raw, marshalErr := json.Marshal(ev)
			if marshalErr != nil || strings.Contains(string(raw), "secret prompt") {
				t.Fatalf("unredacted evidence: %s (%v)", raw, marshalErr)
			}
		})
	}
}
