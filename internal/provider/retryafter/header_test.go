package retryafter

import (
	"net/http"
	"testing"
	"time"
)

func TestMilliseconds(t *testing.T) {
	now := time.Date(2026, 9, 24, 8, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		value string
		want  int64
		valid bool
	}{
		{"2", 2000, true},
		{http.TimeFormat, 0, false},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5000, true},
		{"86401", 0, false},
		{"-1", 0, false},
		{"not-a-delay", 0, false},
	} {
		got := Milliseconds(test.value, now)
		if (got != nil) != test.valid || got != nil && *got != test.want {
			t.Fatalf("Milliseconds(%q) = %v; want valid=%v ms=%d", test.value, got, test.valid, test.want)
		}
	}
}

func TestFromHeadersUsesLongestProviderWaitHint(t *testing.T) {
	now := time.Date(2026, 9, 24, 8, 0, 0, 0, time.UTC)
	reset := now.Add(5 * time.Second).Format(time.RFC3339Nano)
	headers := http.Header{
		"Retry-After":                      []string{"2"},
		"Retry-After-Ms":                   []string{"3000"},
		"X-Ratelimit-Reset-Requests":       []string{"4s"},
		"Anthropic-Ratelimit-Tokens-Reset": []string{reset},
	}
	if got := FromHeaders(headers, now); got == nil || *got != 5000 {
		t.Fatalf("FromHeaders() = %v; want 5000ms", got)
	}
	if got := FromHeaders(http.Header{"Retry-After": []string{"0"}}, now); got == nil || *got != 0 {
		t.Fatalf("zero Retry-After = %v; want an explicit zero wait", got)
	}
	if got := FromHeaders(http.Header{"X-Ratelimit-Reset-Requests": []string{"61s"}}, now); got == nil || *got != 61000 {
		t.Fatalf("long reset = %v; want 61000ms so the caller does not retry early", got)
	}
}
