package anthropic

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// SystemInstructionBlocks preserves the adapter's mandatory system text and
// appends the accepted definition through the shared replacement wrapper.
// A present empty definition is therefore an explicit revocation; nil keeps
// the prior no-definition behavior.
func SystemInstructionBlocks(mandatory string, definition *seam.StandingAgentDefinition) []SystemBlock {
	blocks := make([]SystemBlock, 0, 2)
	if mandatory != "" {
		blocks = append(blocks, SystemBlock{Type: "text", Text: mandatory, Identity: true})
	}
	if definition != nil {
		blocks = append(blocks, SystemBlock{Type: "text", Text: provider.ComposeStandingAgentInstructions(definition.EffectiveInstructions())})
	}
	return blocks
}
