package seam

import "strings"

// BoundedObservedServiceTier retains a provider's exact short wire value.
// Invalid or unbounded values are omitted rather than stored as diagnostics.
func BoundedObservedServiceTier(value string) string {
	if value == "" || len(value) > 64 || strings.TrimSpace(value) != value {
		return ""
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return ""
		}
	}
	return value
}

// PricingServiceTierID returns the exact normalized tier identifier shared by
// official pricing rows and observed provider response tiers. Unknown values
// remain unknown; request intent is never used as a substitute. The one
// exception is a host-estimated row (usagevaluation/request.go), priced at
// standard by the project lead's 2026-11-04 ruling.
func PricingServiceTierID(vendor, value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	switch vendor {
	case "openai":
		switch value {
		case "default": // OpenAI documents this as standard pricing/performance.
			return "standard", true
		case "standard", "batch", "flex", "fast", "ultrafast":
			return value, true
		}
	case "anthropic":
		switch value {
		case "standard", "priority", "batch", "fast":
			return value, true
		}
	case "gemini":
		// Google's pricing tabs and usageMetadata.serviceTier share these words.
		switch value {
		case "standard", "batch", "flex", "priority":
			return value, true
		}
	case "ollama":
		if value == "standard" {
			return "standard", true
		}
	}
	return "", false
}

// ObservedPricingServiceTierID maps the provider's returned service_tier
// literal to the published pricing table's tier vocabulary. It intentionally
// excludes Anthropic speed modes and unknown provider values.
func ObservedPricingServiceTierID(vendor, value string) (string, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	switch vendor {
	case "openai":
		switch value {
		case "default":
			return "standard", true
		case "priority": // OpenAI's response literal for Fast mode.
			return "fast", true
		case "standard", "batch", "flex", "fast", "ultrafast":
			return value, true
		}
	case "anthropic":
		switch value {
		case "standard", "priority", "batch":
			return value, true
		}
	case "gemini":
		switch value {
		case "standard", "batch", "flex", "priority":
			return value, true
		}
	}
	return "", false
}
