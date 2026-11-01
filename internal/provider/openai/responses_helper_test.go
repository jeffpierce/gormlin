package openai

// encodeResponsesRequest is the test view of the Responses body with no
// hosted tools; production calls encodeResponsesRequestWith with the offer.
func encodeResponsesRequest(chatRaw []byte) ([]byte, error) {
	return encodeResponsesRequestWith(chatRaw, nil)
}
