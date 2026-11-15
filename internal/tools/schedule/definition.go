package schedule

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const ToolName = "schedule"

const inputSchema = `{
  "type":"object",
  "properties":{
    "action":{"type":"string","enum":["list","create","update","delete","pause_all","resume_all"]},
    "schedule_id":{"type":"string","minLength":1},
    "cursor":{"type":"string","description":"For list, pass next_cursor from the previous page; omit to start."},
    "interval_seconds":{"type":"integer","minimum":30,"maximum":31536000},
    "cron":{"type":"string","minLength":1},
    "prompt":{"type":"string","minLength":1},
    "enabled":{"type":"boolean"}
  },
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "Your recurring wake-ups. A schedule queues its prompt into your own current Main conversation on a timer (conversation_id in the result), not the conversation it was created from. Timing is exactly one of interval_seconds (a heartbeat: every N seconds, 30 to 31536000) or cron " +
			"(a 5-field expression \"minute hour day-of-month month day-of-week\" in the machine's local time zone; fields accept *, numbers, lists a,b, ranges a-b and steps */n; day-of-week is 0-6 with 0 = Sunday; " +
			"when both day fields are restricted either may match; a local time skipped by a DST change does not fire that day). " +
			"list returns up to 100 schedules with timing, enabled flag and next_due_at. When truncated=true, pass next_cursor as cursor to continue until truncated=false. Listing errors are reported; omit cursor to restart. create takes prompt, exactly one of interval_seconds or cron, and enabled (default false). " +
			"update takes schedule_id and any of prompt, enabled, and one of interval_seconds or cron (setting one replaces the other). A paused (enabled=false) schedule never fires; its paused_by is \"operator\" (paused individually) or \"pause_all\". " +
			"update and delete look up schedule_id directly, including IDs beyond the first list page; lookup failures are reported without changing a schedule. delete takes schedule_id and removes that schedule for good (a schedule you only want stopped should be paused with update). pause_all disables every enabled schedule (all agents, not only yours) and returns {changed, schedule_ids}; resume_all re-enables exactly the ones pause_all paused and leaves individually paused ones paused.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
