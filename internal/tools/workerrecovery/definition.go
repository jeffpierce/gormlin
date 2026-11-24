// Package workerrecovery exposes the single model-facing worker recovery tool.
package workerrecovery

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "worker_recovery"

// Definition advertises one tool whose action-specific strictness is enforced
// by seam.DecodeWorkerRecoveryRequest at the host boundary.
func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Recover a native worker that was cut off. inspect_native (operation_id) reads its recovery record, including an earlier abandonment. abandon_native (operation_id) checks that the original host ended and stops tracking its request here. The remote result stays unknown. retry_native (run_id, task_id) starts the current abandoned native task again and may repeat external effects.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["inspect_native","abandon_native","retry_native"]},"operation_id":{"type":"string"},"run_id":{"type":"string"},"task_id":{"type":"string"}},"required":["action"],"additionalProperties":false}`),
	}
}
