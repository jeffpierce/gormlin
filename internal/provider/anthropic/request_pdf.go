package anthropic

import (
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxAnthropicPDFBytes is the Messages API request ceiling for one PDF
// (32 MB request size, https://platform.claude.com/docs/en/build-with-claude/pdf-support).
const maxAnthropicPDFBytes = 32_000_000

// translatePDFBlock sends an operator-attached PDF as a base64 document block.
// Only a PDF the host hydrated for this dispatch is accepted; any other
// document block has no Messages API form here and is refused by name.
func translatePDFBlock(block seam.ContentBlock) (apiContentBlock, error) {
	if block.MediaType != "application/pdf" {
		return apiContentBlock{}, refuseDetail("unsupported_content_block", fmt.Sprintf("document media type %q has no Anthropic document form", block.MediaType))
	}
	var payload hydratedImagePayload
	if len(block.Data) == 0 || json.Unmarshal(block.Data, &payload) != nil || payload.Encoding != "base64" || payload.Data == "" {
		return apiContentBlock{}, refuseDetail("image_data_invalid", "PDF attachment has no hydrated data")
	}
	decoded, err := base64.StdEncoding.Strict().DecodeString(payload.Data)
	if err != nil || len(decoded) == 0 {
		return apiContentBlock{}, refuseDetail("image_data_invalid", "PDF attachment base64 does not decode")
	}
	if len(decoded) > maxAnthropicPDFBytes {
		return apiContentBlock{}, refuseDetail("image_too_large", fmt.Sprintf("PDF exceeds the %d byte limit", maxAnthropicPDFBytes))
	}
	if block.Size > 0 && int64(len(decoded)) != block.Size {
		return apiContentBlock{}, refuseDetail("image_data_invalid", fmt.Sprintf("PDF size %d does not match declared size %d", len(decoded), block.Size))
	}
	return apiContentBlock{Type: "document", Title: block.Filename,
		Source: &apiImageSource{Type: "base64", MediaType: "application/pdf", Data: payload.Data}}, nil
}

// SupportsPDFInput: the Messages API reads PDFs natively as document blocks.
func (*Adapter) SupportsPDFInput() bool { return true }
