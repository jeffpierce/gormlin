package seam

const (
	ProviderVendorAnthropic = "VENDOR-ANTHROPIC"
	ProviderVendorOpenAI    = "VENDOR-OPENAI"
	ProviderVendorGemini    = "VENDOR-GEMINI"
	PricingSourceAnthropic  = "anthropic"
	PricingSourceOpenAI     = "openai"
	PricingSourceGemini     = "gemini"
)

// PricingSourceVendorID maps exact provider vendor identity to one supported
// published pricing source. It does not transform or infer model identities.
func PricingSourceVendorID(providerVendorID string) (string, bool) {
	switch providerVendorID {
	case ProviderVendorAnthropic, PricingSourceAnthropic:
		return PricingSourceAnthropic, true
	case ProviderVendorOpenAI, PricingSourceOpenAI:
		return PricingSourceOpenAI, true
	case ProviderVendorGemini, PricingSourceGemini:
		return PricingSourceGemini, true
	default:
		return "", false
	}
}
