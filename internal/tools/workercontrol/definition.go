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
		Description: "Inspect or control one of your running worker operations by its operation_id. Replies for steer, stop, detach and query are compact; worker_read returns the full record. Use the accepted_operation_id from query or spawn_status, not a spawn's origin id. stop (operation_id) cancels it now; stopping one that is already stopping or already over succeeds and the reply's disposition says so (acted, already_stopping, already_ended, not_found). detach (operation_id, and job_id from the exec result or waiter_id from query) moves one command the worker is waiting on to the background; the disposition says acted, already_background, already_stopping or already_ended. Both act at once on whatever is live now, so there is nothing to copy from query first. steer (operation_id, text, mode) sends a correction: graceful (default) sends it to the running turn when supported or queues it for the next safe boundary. Forceful requests interruption and keeps completed work. A steer never answers a task_hold. Use dag rule_hold to answer the worker's question. query (operation_id) returns its state, outcome and, while it is live, its foreground waiters. read (command_id) re-reads a control command's result; history (operation_id, optional usage_attempt_id and limit) lists its control events. Every control gets its own command_id, so several can go in one turn. Use these controls rather than spawning replacement work. Only unused text, detail, limit, before_sequence, decision, title, intent and reason fields are ignored and logged; other unused fields are refused by name. job_id and waiter_id select detach targets, usage_attempt_id narrows history, command_id selects a read receipt, and mode selects steer delivery, so those selectors are refused on other actions. Attempt and version selectors are also refused when unsupported.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","description":"query={action,operation_id}; stop={action,operation_id}; steer={action,operation_id,text[,mode]}; detach={action,operation_id,job_id|waiter_id}; read={action,command_id}; history={action,operation_id[,usage_attempt_id,limit]}","enum":["query","stop","steer","detach","read","history"]},"operation_id":{"type":"string","description":"The worker operation to inspect or control (not for read)."},"usage_attempt_id":{"type":"string","description":"history only: optional usage-attempt filter."},"job_id":{"type":"string","description":"detach only: the job_id of the waiting command (an exec result carries it). Use this or waiter_id."},"waiter_id":{"type":"string","description":"detach only: a waiter_id from query's target.foreground_waiters. Use this or job_id."},"text":{"type":"string","description":"steer only: the correction (nonblank)."},"mode":{"type":"string","enum":["graceful","forceful"],"description":"steer only: graceful (default) delivers mid-turn when supported or queues at a safe boundary; forceful interrupts, keeping completed work."},"command_id":{"type":"string","description":"read only: a command_id returned by an earlier control."},"limit":{"type":"integer","minimum":1,"maximum":128}},"required":["action"],"additionalProperties":true}`),
	}
}
