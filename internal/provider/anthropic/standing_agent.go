package anthropic

// SystemInstructionBlocks preserves the adapter's mandatory system text and
// appends the request's standing text, which the caller takes from
// provider.RequestStandingInstructions: the built-in operating prompt and the
// definition through the shared replacement wrapper. A present empty
// definition is an explicit revocation; empty standing text adds no block.
func SystemInstructionBlocks(mandatory, standing string) []SystemBlock {
	blocks := make([]SystemBlock, 0, 2)
	if mandatory != "" {
		blocks = append(blocks, SystemBlock{Type: "text", Text: mandatory, Identity: true})
	}
	if standing != "" {
		blocks = append(blocks, SystemBlock{Type: "text", Text: standing})
	}
	return blocks
}
