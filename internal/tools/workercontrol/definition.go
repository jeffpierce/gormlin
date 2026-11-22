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
		Description: "Inspect or control one of your running worker operations. query (operation_id) returns its state and outcome, and a target while it is live. Use the accepted_operation_id from query or spawn_status, not a spawn's origin id. stop (target) and detach (target, waiter) take the target, and one waiter from target.foreground_waiters, copied unchanged from query as JSON objects. steer (target {operation_id}, text, mode) sends a correction: graceful, the default, queues it for the worker's next tool or response boundary; forceful interrupts it and keeps completed work. A steer receipt means the correction was queued; watch the worker to see it acted on. read (command_id) re-reads a control command's result; history (operation_id, optional usage_attempt_id and limit) lists its control events. Use these controls rather than spawning replacement work.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","description":"query={action,operation_id}; stop={action,target}; steer={action,target,text[,mode]}; detach={action,target,waiter}; read={action,command_id}; history={action,operation_id[,usage_attempt_id,limit]}","enum":["query","stop","steer","detach","read","history"]},"operation_id":{"type":"string","description":"Query/history only. Mutations use target.operation_id."},"usage_attempt_id":{"type":"string","description":"history only: optional usage-attempt filter."},"target":{"type":"object","description":"stop/detach: the target from query, unchanged. steer: {operation_id: accepted_operation_id} is enough. Pass an object, not a JSON string."},"waiter":{"type":"object","description":"detach only: one entry of query's target.foreground_waiters, unchanged."},"text":{"type":"string","description":"steer only: the correction (nonblank)."},"mode":{"type":"string","enum":["graceful","forceful"],"description":"steer only: graceful (default) queues at a safe boundary; forceful interrupts, keeping completed work."},"command_id":{"type":"string","description":"read only: a command_id returned by an earlier control."},"limit":{"type":"integer","minimum":1,"maximum":128}},"required":["action"],"additionalProperties":false}`),
	}
}
