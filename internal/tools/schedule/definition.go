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
    "trigger_server":{"type":"string","minLength":1,"description":"MCP server name as configured in Gormlin."},
    "trigger_uri":{"type":"string","minLength":1,"description":"Resource uri exactly as that server lists it."},
    "trigger_selector":{"type":"string","minLength":1,"maxLength":1024,"description":"browser_tab trigger only: the CSS selector of the element whose text is watched in the open tab at trigger_uri (a page URL, no trigger_server)."},
    "trigger_min_gap_seconds":{"type":"integer","minimum":0,"maximum":86400,"description":"Least time between two firings; default 5."},
    "trigger_while_busy":{"type":"string","enum":["drop","hold"],"description":"A change while you are busy: drop it (default) or hold it until the current turn ends."},
    "prompt":{"type":"string","minLength":1},
    "enabled":{"type":"boolean"}
  },
  "required":["action"],
  "additionalProperties":false
}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: "Your recurring wake-ups. A schedule queues its prompt into your own current Main conversation on a timer (conversation_id in the result), not the conversation it was created from. Timing is exactly one of interval_seconds (a heartbeat: every N seconds, 30 to 31536000), cron " +
			"(a 5-field expression \"minute hour day-of-month month day-of-week\" in the machine's local time zone; fields accept *, numbers, lists a,b, ranges a-b and steps */n; day-of-week is 0-6 with 0 = Sunday; " +
			"when both day fields are restricted either may match; a local time skipped by a DST change does not fire that day), or a trigger: trigger_server and trigger_uri for an MCP resource change, or trigger_uri (the tab's page URL) with trigger_selector (the CSS selector of the element whose text is watched) for an open browser tab, with optional trigger_min_gap_seconds and trigger_while_busy. " +
			"A trigger fires the schedule when that MCP server reports a change to that resource, or (browser_tab) when the text of the watched element changes in an open tab at that URL, at most once per min gap; a change that arrives while you are busy is dropped or held per trigger_while_busy. A browser_tab notice carries no page text: the prompt should say what to read and reply to with the browser tool. " +
			"list returns up to 100 schedules with timing, enabled flag and next_due_at (a trigger schedule shows its trigger with listening state and last_fired_at, and has no next_due_at until a change makes it due). When truncated=true, pass next_cursor as cursor for the next page. create takes prompt, exactly one of the three timings, and enabled (default false). " +
			"update takes schedule_id and any of prompt, enabled, and one of the three timings (setting one replaces the others; trigger_* arguments alone on a trigger schedule change just those fields). A paused (enabled=false) schedule never fires; its paused_by is \"operator\" (paused individually) or \"pause_all\". " +
			"delete (schedule_id) removes the schedule; deleting one already gone succeeds. Work it already queued can finish. To pause future occurrences, update it to enabled=false. pause_all disables every enabled schedule (all agents, not only yours) and returns {changed, schedule_ids}; resume_all re-enables exactly the ones pause_all paused and leaves individually paused ones paused. Resuming skips missed runs, keeps future clock times and discards any pending trigger notice.",
		InputSchema: json.RawMessage(inputSchema),
	}
}
