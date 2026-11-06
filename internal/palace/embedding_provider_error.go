package palace

import (
	"encoding/json"
	"strings"
)

const embeddingProviderErrorRunes = 200

// embeddingInputTooLongCause marks an entry the embedding model refused for
// length. It stays unindexed (no truncated vector is ever saved) and the Palace
// surfaces show it under this cause.
const embeddingInputTooLongCause = "embedding_input_exceeds_context"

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

func jsonString(text string) string {
	raw, _ := json.Marshal(text)
	return string(raw)
}
