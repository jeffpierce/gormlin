package runartifacts

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "run_artifacts", Description: "Attach files, commits or retained resources (job output, DAG log export, transcript) to a Jobs run, with an intent. DAG workers may omit run_id; the host uses the accepted worker's recorded run and task. Other callers provide run_id. The host records the caller, run, task, workspace and sizes. A file or commit may name a repository; the default is your workspace.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["publish"]},"run_id":{"type":"string","minLength":1,"maxLength":512},"intent":{"type":"string","minLength":1,"maxLength":4096},"files":{"type":"array","maxItems":128,"items":{"type":"object","properties":{"path":{"type":"string","minLength":1,"maxLength":4096},"location_intent":{"type":"string","enum":["workspace","outside"]},"repository":{"type":"string","minLength":1,"maxLength":4096}},"required":["path","location_intent"],"additionalProperties":false}},"commits":{"type":"array","maxItems":32,"items":{"type":"object","properties":{"commit":{"type":"string","minLength":7,"maxLength":64},"repository":{"type":"string","minLength":1,"maxLength":4096},"paths":{"type":"array","minItems":1,"maxItems":128,"items":{"type":"string","minLength":1,"maxLength":4096},"uniqueItems":true}},"required":["commit","paths"],"additionalProperties":false}},"resources":{"type":"array","maxItems":128,"items":{"type":"object","properties":{"kind":{"type":"string","enum":["job_output","dag_log_export","transcript"]},"resource_id":{"type":"string","minLength":1,"maxLength":512},"attempt_id":{"type":"string","maxLength":512}},"required":["kind","resource_id"],"additionalProperties":false}}},"required":["action","intent"],"additionalProperties":false}`)}
}
