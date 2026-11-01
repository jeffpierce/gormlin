package anthropic

import "github.com/jeffpierce/gormlin/internal/seam"

// testBuildAPIRequest returns the wire body the live codec sends for input.
// Production callers use BuildAPIRequestReport, which also returns the
// decision report; the tests only need the bytes.
func testBuildAPIRequest(input RequestInput) ([]byte, error) {
	raw, _, err := BuildAPIRequestReport(input)
	return raw, err
}

// testBuildAPIRequestFromContent covers the single-turn image and content
// tests through the same canonical-to-provider path as a multi-turn request.
func testBuildAPIRequestFromContent(model string, maxTokens int, content seam.Content, system any, tools any, stream bool) ([]byte, error) {
	return testBuildAPIRequest(RequestInput{
		Model: model, MaxTokens: maxTokens,
		Messages: []Turn{{Role: "user", Content: content}},
		System:   system, Tools: tools, Stream: stream,
	})
}
