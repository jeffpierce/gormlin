package palace

import "strings"

const embeddingProviderErrorRunes = 200

// boundedProviderError is the provider's own error text for the receipt: one
// line, capped, so the cause is visible without reading source. Ollama's
// embed errors describe the limit hit; the request input is never echoed.
func boundedProviderError(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "(provider sent no error text)"
	}
	if runes := []rune(text); len(runes) > embeddingProviderErrorRunes {
		return string(runes[:embeddingProviderErrorRunes]) + "..."
	}
	return text
}
