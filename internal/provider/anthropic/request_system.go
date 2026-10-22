package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// buildSystemBlocks keeps system identity separate from conversation turns.
func buildSystemBlocks(value any) ([]SystemBlock, error) {
	if value == nil {
		return nil, nil
	}
	switch system := value.(type) {
	case string:
		return []SystemBlock{{Type: "text", Text: system}}, nil
	case []string:
		blocks := make([]SystemBlock, 0, len(system))
		for _, text := range system {
			blocks = append(blocks, SystemBlock{Type: "text", Text: text})
		}
		return blocks, nil
	case []SystemBlock:
		return append([]SystemBlock(nil), system...), nil
	case seam.Content:
		blocks := make([]SystemBlock, 0, len(system.Blocks))
		for i, block := range system.Blocks {
			if block.Type != seam.ContentBlockText && block.Type != seam.ContentBlockReasoning {
				return nil, refuseDetail("unsupported_content_block", fmt.Sprintf("system block %d is not text", i))
			}
			blocks = append(blocks, SystemBlock{Type: "text", Text: block.Text})
		}
		return blocks, nil
	default:
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("anthropic request: marshal system blocks: %w", err)
		}
		var blocks []SystemBlock
		if err := json.Unmarshal(raw, &blocks); err != nil {
			return nil, fmt.Errorf("anthropic request: decode system blocks: %w", err)
		}
		return blocks, nil
	}
}
