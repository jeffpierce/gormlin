package providermodels

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "provider_models"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "list_models lists the saved model inventory (it does not contact providers), 20 compact rows per page; total_models and next_offset tell you what remains. Filter by account, route, vendor, model and purpose text; full_detail adds capability metadata. Each selectable model carries route_model_choices to pass as route_model; a model that cannot chat (embedding, speech, image, moderation) has an unavailable_reason and none.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list"]},"account":{"type":"string","maxLength":256,"description":"Case-insensitive substring of account ID, label, or shortname."},"route":{"type":"string","maxLength":256,"description":"Case-insensitive substring of route ID, type ID, or label."},"vendor":{"type":"string","maxLength":256,"description":"Case-insensitive substring of vendor ID."},"model":{"type":"string","maxLength":256,"description":"Case-insensitive substring of model ID or display name."},"purpose":{"type":"string","maxLength":128,"description":"Match provider-reported methods or capabilities (effort, reasoning, thinking); not guessed from the model name."},"purpose_unknown_match":{"type":"string","enum":["include","exclude"],"description":"Models with no reported purpose: include (default) or exclude."},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Results per page; defaults to 20."},"full_detail":{"type":"boolean","description":"Include capability and extended model metadata."}}}`),
	}
}
