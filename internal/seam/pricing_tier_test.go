package seam

import (
	"strings"
	"testing"
)

func TestObservedPricingServiceTierIDUsesProviderResponseVocabulary(t *testing.T) {
	cases := []struct {
		vendor, observed, want string
		ok                     bool
	}{
		{"openai", "default", "standard", true},
		{"openai", "priority", "fast", true},
		{"openai", "flex", "flex", true},
		{"openai", "scale", "", false},
		{"anthropic", "priority", "priority", true},
		{"anthropic", "batch", "batch", true},
		{"anthropic", "fast", "", false},
	}
	for _, test := range cases {
		got, ok := ObservedPricingServiceTierID(test.vendor, test.observed)
		if got != test.want || ok != test.ok {
			t.Errorf("%s %q = %q, %t; want %q, %t", test.vendor, test.observed, got, ok, test.want, test.ok)
		}
	}
}

func TestBoundedObservedServiceTierKeepsOnlyShortSafeLiterals(t *testing.T) {
	if got := BoundedObservedServiceTier("priority"); got != "priority" {
		t.Fatalf("bounded tier = %q", got)
	}
	for _, invalid := range []string{" priority", "fast\n", strings.Repeat("x", 65)} {
		if got := BoundedObservedServiceTier(invalid); got != "" {
			t.Errorf("invalid tier %q retained as %q", invalid, got)
		}
	}
}
