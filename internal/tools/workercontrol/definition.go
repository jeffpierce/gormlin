// Package workercontrol exposes the common live-control authority to accepted AI callers.
package workercontrol

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "worker_control"

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: "Inspect retained worker state or control an exact accepted operation belonging to your principal. query uses {action,operation_id}. inspection distinguishes child_origin IDs from accepted_operation IDs and reports retained outcome even after completion. A child admission operation_id is not its provider invocation: inspect inspection.accepted_operation_id or child status.accepted_operation_id. No live target is returned for an origin alias or a completed operation; retained_active alone is not proof of liveness. stop/detach require target copied unchanged from a live query; detach additionally selects one exact target.foreground_waiters entry. steer uses {action,target:{operation_id:accepted_operation_id},text,mode?}; the host resolves that accepted operation, never a child-origin alias. mode graceful is the default; forceful requests interruption with completed work preserved. Pass target/waiter as raw objects. Actor authority comes from this accepted tool call. steer text must be nonblank UTF-8. Mutation command IDs are host-derived. read uses returned command_id to inspect retained control evidence without resending; history uses {action,operation_id[,usage_attempt_id,limit]}. Acknowledgement is not task completion or proof a correction was followed. Ordinary graceful steer queues for a safe tool/response boundary; queued is not delivered. Never spawn replacement work to imitate controls.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","description":"query={action,operation_id}; stop={action,target}; steer={action,target,text[,mode]}; detach={action,target,waiter}; read={action,command_id}; history={action,operation_id[,usage_attempt_id,limit]}","enum":["query","stop","steer","detach","read","history"]},"operation_id":{"type":"string","description":"Query/history only. Mutations use target.operation_id."},"usage_attempt_id":{"type":"string","description":"history only: optional exact usage-attempt filter."},"target":{"type":"object","description":"Stop/detach: complete unchanged live target returned by query. Steer: {operation_id:exact_accepted_operation_id} is sufficient. Pass raw object values, never quoted JSON strings."},"waiter":{"type":"object","description":"Detach only: one exact foreground waiter copied unchanged from query.target.foreground_waiters."},"text":{"type":"string","description":"Steer only: nonblank UTF-8 correction."},"mode":{"type":"string","enum":["graceful","forceful"],"description":"Steer only. Default graceful queues a correction at a safe boundary; forceful requests interruption with completed work preserved."},"command_id":{"type":"string","description":"read only: exact retained control command ID."},"limit":{"type":"integer","minimum":1,"maximum":128}},"required":["action"],"additionalProperties":false}`),
	}
}
