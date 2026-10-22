package onboardingkey

import "github.com/jeffpierce/gormlin/internal/seam"

func modelReadRoute(provider seam.APIKeyProvider) string {
	switch provider {
	case seam.APIKeyProviderOpenAI:
		return "openai.models"
	case seam.APIKeyProviderAnthropic, seam.APIKeyProviderAnthropicSubscriptionToken:
		return "anthropic.models"
	case seam.APIKeyProviderOllama:
		return "ollama.models"
	default:
		return "provider.models"
	}
}
