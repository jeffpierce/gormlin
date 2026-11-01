package openai

import (
	"strings"
	"testing"
)

func TestRejectionCategoryExcludesProviderMessage(t *testing.T) {
	body := `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","param":"temperature","message":"secret transcript text"}}`
	category, parameter := rejectionCategory(strings.NewReader(body))
	if category != "unsupported_parameter" || parameter != "temperature" {
		t.Fatalf("category=%q parameter=%q", category, parameter)
	}
	category, parameter = rejectionCategory(strings.NewReader(`{"error":{"type":"injected value","param":"secret transcript text"}}`))
	if category != "non_token_value" || parameter != "non_token_value" {
		t.Fatalf("untrusted category=%q parameter=%q", category, parameter)
	}
}
