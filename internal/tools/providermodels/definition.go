package providermodels

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "provider_models"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "list reads retained provider model inventory without contacting a provider or refreshing it. Defaults to compact model rows and 20 results per page; total_models and next_offset report remaining matches. Use account, route, vendor, model, and purpose text filters. Purpose matches provider-reported methods or known reported effort/thinking capability; unknown purpose matching defaults to include and can be set to exclude. full_detail opts into capability and extended model metadata. Each returned model includes exact usable route_model_choices when its route is selectable; a model whose unavailable_reason says it cannot chat (for example an embedding, speech, image, or moderation model) carries none.",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list"]},"account":{"type":"string","maxLength":256,"description":"Case-insensitive substring of account ID, label, or shortname."},"route":{"type":"string","maxLength":256,"description":"Case-insensitive substring of route ID, type ID, or label."},"vendor":{"type":"string","maxLength":256,"description":"Case-insensitive substring of vendor ID."},"model":{"type":"string","maxLength":256,"description":"Case-insensitive substring of model ID or display name."},"purpose":{"type":"string","maxLength":128,"description":"Match provider-reported methods or known capabilities (effort/reasoning/thinking). Does not infer by model name."},"purpose_unknown_match":{"type":"string","enum":["include","exclude"],"description":"How to handle models without a known reported purpose match; defaults to include."},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":100,"description":"Results per page; defaults to 20."},"full_detail":{"type":"boolean","description":"Include capability and extended provider model metadata."}}}`),
	}
}
