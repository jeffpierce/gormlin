package websearch

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestSearchQuotaDoesNotPauseNextSearch(t *testing.T) {
	for _, tc := range []struct {
		status            int
		code, reset, want string
	}{
		{429, "QUOTA_LIMITED", "60, 86400, 1", time.Now().UTC().Add(24 * time.Hour).Format(time.DateOnly)},
		{429, "QUOTA_LIMITED", "1, bad", "next month"},
		{402, "CREDIT_EXHAUSTED", "60, 86400", "credit"},
		{402, "USAGE_LIMIT_EXCEEDED", "", "monthly limit"},
		{402, "", "", "account"},
	} {
		t.Run(tc.code+tc.reset, func(t *testing.T) {
			gate := &rateGate{}
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
				}
				headers := http.Header{}
				headers.Set("X-RateLimit-Reset", tc.reset)
				body := `{"error":{"code":"` + tc.code + `","detail":"private RATE_LIMITED"}}`
				if tc.code == "" {
					body = ""
				}
				return &http.Response{StatusCode: tc.status, Header: headers, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			h := handler(tools.AllowAllLocal{}, handlerConfig{client: client, gate: gate, key: func() string { return "test" }})
			result, err := h(searchContext(), retryCall())
			if err != nil || !result.IsError || calls != 1 || !gate.pauseUntil.IsZero() || strings.Contains(result.Content, "private") {
				t.Fatalf("calls=%d pause=%v result=%s err=%v", calls, gate.pauseUntil, result.Content, err)
			}
			for _, want := range []string{"ERR-WEB-SEARCH-QUOTA", tc.want, "Retrying won't help", "fetch_page"} {
				if !strings.Contains(result.Content, want) {
					t.Fatalf("missing %q: %s", want, result.Content)
				}
			}
			if result, err = h(searchContext(), retryCall()); err != nil || result.IsError || calls != 2 {
				t.Fatalf("next search: calls=%d result=%s err=%v", calls, result.Content, err)
			}
		})
	}
}

func TestSearchThrottleFallback(t *testing.T) {
	for _, tc := range []struct{ name, body, reset string }{
		{"empty", "", ""},
		{"malformed reset", `{"error":{"code":"RATE_LIMITED","detail":"private QUOTA_LIMITED"}}`, "bad, 86400"},
		{"oversized", strings.Repeat(" ", 4096) + `{"error":{"code":"QUOTA_LIMITED"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			var body *strings.Reader
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls++
				body = strings.NewReader(tc.body)
				headers := http.Header{}
				headers.Set("X-RateLimit-Reset", tc.reset)
				return &http.Response{StatusCode: 429, Header: headers, Body: io.NopCloser(body)}, nil
			})}
			h := handler(tools.AllowAllLocal{}, handlerConfig{client: client, gate: &rateGate{}, key: func() string { return "test" }})
			result, err := h(searchContext(), retryCall())
			if err != nil || !result.IsError || calls != 3 || !strings.Contains(result.Content, "ERR-WEB-SEARCH-RATE-LIMIT") || strings.Contains(result.Content, "quota") || strings.Contains(result.Content, "private") || len(tc.body)-body.Len() != min(len(tc.body), 4096) {
				t.Fatalf("calls=%d read=%d result=%s err=%v", calls, len(tc.body)-body.Len(), result.Content, err)
			}
		})
	}
}
