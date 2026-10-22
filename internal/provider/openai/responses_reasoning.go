package openai

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func responsesReasoningBlock(id, encrypted string, source []struct {
	Type string `json:"type"`
	Text string `json:"text"`
}, binding seam.BindingCoordinate) (seam.ContentBlock, error) {
	summary := make([]responsesSummaryPart, 0, len(source))
	var text strings.Builder
	for _, part := range source {
		if part.Type != "summary_text" || len(part.Text) > 256<<10 {
			return seam.ContentBlock{}, errors.New("openai: invalid reasoning summary item")
		}
		summary = append(summary, responsesSummaryPart{Type: part.Type, Text: part.Text})
		text.WriteString(part.Text)
	}
	block := seam.ContentBlock{Type: seam.ContentBlockReasoning, Text: text.String(), ProviderItemID: id}
	if encrypted != "" {
		if len(encrypted) > 256<<10 {
			return seam.ContentBlock{}, errors.New("openai: reasoning continuation exceeds bound")
		}
		data, err := json.Marshal(summary)
		if err != nil {
			return seam.ContentBlock{}, err
		}
		block.Data = data
		block.ProviderPart = &seam.ProviderPartState{Format: seam.OpenAIEncryptedReasoningV1,
			Binding: binding, Signature: encrypted}
	}
	return block, nil
}
