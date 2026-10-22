package outcome

// ollamaRefusalSentences word the Ollama adapter's own pre-send refusal codes
// that the shared table (presentation_refusal.go) does not already cover.
// Every one happens before /api/chat is sent. Route and account refusals
// (unreachable daemon, relay account, cloud status, local-only model) carry
// their own typed sentence from the adapter (preflight_refusal.go).
var ollamaRefusalSentences = map[string]string{
	"invalid_image_input":                 "An image in this conversation is not a usable image for Ollama. No request was sent. Remove the image and attach it again.",
	"image_not_hydrated":                  "Gormlin could not load an image in this conversation for Ollama. No request was sent. Remove the image and attach it again, or start a new conversation.",
	"invalid_image_encoding":              "An image in this conversation is empty or corrupt in Gormlin's saved copy. No request was sent. Remove the image and attach it again.",
	"invalid_structured_text":             "A structured text block in this conversation's history is malformed. No request was sent. Send again from an earlier message, or start a new conversation.",
	"structured_text_mirror_mismatch":     "A structured text block in this conversation's history disagrees with its saved copy. No request was sent. Send again from an earlier message, or start a new conversation.",
	"tool_call_label_mismatch":            "A tool call in this conversation's history disagrees with its saved label. No request was sent. Send again from an earlier message, or start a new conversation.",
	"tool_call_mirror_mismatch":           "A tool call in this conversation's history disagrees with its saved copy. No request was sent. Send again from an earlier message, or start a new conversation.",
	"tool_result_mirror_mismatch":         "A tool result in this conversation's history disagrees with its saved copy. No request was sent. Send again from an earlier message, or start a new conversation.",
	"credential_application_failed":       "Gormlin could not apply this account's credential to the Ollama request. No request was sent. Check the account in Admin › Providers.",
	"local_policy_applied_authentication": "The local Ollama connection was about to send an authentication header, which local requests never carry. No request was sent. Check the account in Admin › Providers.",
	"credential_changed_request_target":   "The account's credential changed where the Ollama request would go. No request was sent. Check the account in Admin › Providers.",
	"request_construction_failed":         "Gormlin could not build the Ollama request for this endpoint. No request was sent. Check the connection's address in Admin › Providers.",
}

func init() {
	for reason, sentence := range ollamaRefusalSentences {
		if _, exists := refusalSentences[reason]; !exists {
			refusalSentences[reason] = sentence
		}
	}
}
