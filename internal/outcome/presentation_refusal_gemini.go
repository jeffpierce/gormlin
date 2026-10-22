package outcome

// Refusal codes first named by the Gemini adapter's preflight. They live in
// their own file so concurrent edits to the shared table do not collide; the
// wording follows refusalSentences: what was wrong, that nothing was sent,
// and what to do.
func init() {
	for code, sentence := range map[string]string{
		"invalid_model_id":             "The selected model ID is not a valid model name for this route. No request was sent. Choose a model from this account's list in Admin.",
		"http_credential_required":     "The selected account has no API-key credential for this route. No request was sent. Check this account's credential in Admin.",
		"credential_apply_failed":      "Gormlin could not attach the selected account's API key to the request. No request was sent. Check this account's credential in Admin.",
		"dispatch_coordinate_mismatch": "The selected model changed between accepting this message and sending it. No request was sent. Send again.",
		"request_build_failed":         "Gormlin could not build the HTTP request for this route. No request was sent. The adapter's preflight warning in the log has the exact cause.",
		"image_over_request_bound":     "An image in this message is larger than Gormlin's own Gemini request bound (64 MiB once encoded); Gemini itself accepts more. No request was sent. Use a smaller image, or remove it.",
	} {
		if _, exists := refusalSentences[code]; !exists {
			refusalSentences[code] = sentence
		}
	}
}
