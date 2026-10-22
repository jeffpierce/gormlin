package credentialsource

import (
	"net/http"
	"testing"
)

// The same subscription lease serves Messages and the provider's read-only
// inventory. Neither a different path nor an alternate host gets that token.
func TestAnthropicSubscriptionModelListingTarget(t *testing.T) {
	for _, tc := range []struct {
		method, target string
		want           bool
	}{
		{http.MethodPost, "https://api.anthropic.com/v1/messages", true},
		{http.MethodGet, "https://api.anthropic.com/v1/models", true},
		{http.MethodPost, "https://api.anthropic.com/v1/models", false},
		{http.MethodGet, "https://api.anthropic.com/v1/models?page=2", false},
		{http.MethodGet, "https://example.invalid/v1/models", false},
		{http.MethodGet, "https://api.anthropic.com/v1/models/extra", false},
	} {
		request, err := http.NewRequest(tc.method, tc.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := anthropicSubscriptionTarget(request); got != tc.want {
			t.Fatalf("%s %s: allowed=%t, want %t", tc.method, tc.target, got, tc.want)
		}
	}
}
