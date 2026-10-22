package codex

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type dynamicToolContent struct {
	Type     string  `json:"type"`
	Text     *string `json:"text,omitempty"`
	ImageURL string  `json:"imageUrl,omitempty"`
}
type dynamicToolResponse struct {
	ContentItems []dynamicToolContent `json:"contentItems"`
	Success      bool                 `json:"success"`
}

func hostToolResponse(result seam.ToolResult) dynamicToolResponse {
	reply := dynamicToolResponse{ContentItems: []dynamicToolContent{}, Success: !result.IsError}
	for _, b := range result.Content.Blocks {
		switch b.Type {
		case seam.ContentBlockText:
			text := b.Text
			if text == "" && len(b.Data) > 0 && json.Valid(b.Data) {
				text = string(b.Data)
			}
			reply.ContentItems = append(reply.ContentItems, dynamicToolContent{Type: "inputText", Text: &text})
		case seam.ContentBlockImage:
			image, err := codexImageInput(b)
			if err == nil {
				reply.ContentItems = append(reply.ContentItems, dynamicToolContent{Type: "inputImage", ImageURL: image.URL})
			} else {
				reply.Success = false
				reply.ContentItems = append(reply.ContentItems, hostReplyText("Image result is available to the operator, but verified image bytes could not be attached to this provider reply."))
			}
		default:
			reply.ContentItems = append(reply.ContentItems, hostReplyText("Host result contains content that this native tool reply cannot represent."))
		}
	}
	if len(reply.ContentItems) == 0 {
		reply.ContentItems = append(reply.ContentItems, hostReplyText("Host tool returned no content."))
	}
	return reply
}

func hostResultImageStats(result seam.ToolResult) (count int, bytes int64) {
	var walk func(seam.Content, int)
	walk = func(content seam.Content, depth int) {
		if depth > 16 {
			return
		}
		for _, block := range content.Blocks {
			if block.Type == seam.ContentBlockImage {
				count++
				bytes += block.Size
			}
			if block.ToolResult != nil {
				walk(block.ToolResult.Content, depth+1)
			}
		}
	}
	walk(result.Content, 0)
	return count, bytes
}

func hostReplyText(text string) dynamicToolContent {
	return dynamicToolContent{Type: "inputText", Text: &text}
}

func failedDynamicImageReply() dynamicToolResponse {
	return dynamicToolResponse{Success: false, ContentItems: []dynamicToolContent{hostReplyText("The canonical tool result remains available to Gormlin, but verified image bytes could not be attached to the provider reply.")}}
}
