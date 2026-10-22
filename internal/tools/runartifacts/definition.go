package runartifacts

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "run_artifacts", Description: "Publish explicit files or qualified retained resources to this actual Jobs run. The host stamps caller, run/task, workspace, bytes, and observed evidence. Supply only literal paths, intent, or exact existing resource references. A file or commit may name an optional repository path; omission uses the accepted caller workspace. This does not claim a commit, author, process exit, or result.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["publish"]},"run_id":{"type":"string","minLength":1,"maxLength":512},"intent":{"type":"string","minLength":1,"maxLength":4096},"files":{"type":"array","maxItems":128,"items":{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"location_intent":{"type":"string","enum":["workspace","outside"]},"repository":{"type":"string","minLength":1,"maxLength":4096}},"required":["path","location_intent"],"additionalProperties":false}},"commits":{"type":"array","maxItems":32,"items":{"type":"object","properties":{"commit":{"type":"string","minLength":7,"maxLength":64},"repository":{"type":"string","minLength":1,"maxLength":4096},"paths":{"type":"array","minItems":1,"maxItems":128,"items":{"type":"string","minLength":1,"maxLength":4096},"uniqueItems":true}},"required":["commit","paths"],"additionalProperties":false}},"resources":{"type":"array","maxItems":128,"items":{"type":"object","properties":{"kind":{"type":"string","enum":["job_output","dag_log_export","transcript"]},"resource_id":{"type":"string","minLength":1,"maxLength":512},"attempt_id":{"type":"string","maxLength":512}},"required":["kind","resource_id"],"additionalProperties":false}}},"required":["action","run_id","intent"],"additionalProperties":false}`)}
}
