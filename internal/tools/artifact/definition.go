package artifact

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        "artifact",
		Description: "Hand a file to the operator with create or update. Provide either UTF-8 content up to 1 MiB or path to a file you made up to 128 MiB; the host detects its family, media type, and filename extension from the bytes. The result is a small receipt. Supported output includes documents, spreadsheets, PDFs, images, audio, video, archives, code and text. get returns a receipt; set include_content:true to reread text-family content. list returns this conversation's newest receipts with offset and limit paging. Updates create immutable versions.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["create","update","get","list"]},"id":{"type":"string","maxLength":64},"version":{"type":"integer","minimum":1},"title":{"type":"string","maxLength":200},"kind":{"type":"string","enum":["html","svg","markdown","mermaid"]},"family":{"type":"string","enum":["image","svg","html","mermaid","markdown","code","text","spreadsheet","pdf","document","presentation","audio","video","archive","file"]},"filename":{"type":"string","maxLength":255},"language":{"type":"string","maxLength":64},"content":{"type":"string","maxLength":1048576},"path":{"type":"string","maxLength":4096},"include_content":{"type":"boolean"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":0,"maximum":100}},"required":["action"],"additionalProperties":false}`),
	}
}
