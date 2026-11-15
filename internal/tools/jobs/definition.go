package jobs

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name:        ToolName,
		Description: fmt.Sprintf("Inspect retained background exec commands (exec background=true), separate from the Jobs system. Use dag action=spec_submit to start a job through the Jobs system. This tool inspects background exec commands for the accepted caller's principal on this machine, including earlier host launches. Cancellation still requires the original producer host and its owned process; visibility alone grants no control. list returns up to 50 jobs by default, at most 100; reuse its opaque next_cursor. status/output/cancel require both exact job_id and job_attempt_id. output cursor is a byte offset, initially 0; max_bytes is at most %d and replies have at most %d parts. Output parts preserve stdout/stderr raw bytes as data_base64 with explicit gaps and coverage; never interpret unknown tails as empty output. cancel takes job_id and job_attempt_id; its stable command identity comes from this tool call. Admission/request acceptance proves neither running nor completion. status reports the observed retained state: accepted, starting, running, or terminal. Report that state accurately; inspect terminal outcome and output before claiming success. A cancel receipt is a request, not proof of termination; query status afterwards. Background exec commands survive the creating turn, tool cancellation and tab detach. Restart never automatically reruns a retained job. Any job file (background command, DAG run, goal, child assignment) can leave the active view: archive moves a finished job into the archive, unarchive brings it back, and delete removes it and its log for good; each takes job_id only. archived lists this principal's verified archived jobs, newest first; pass next_cursor and an optional limit up to 100 to continue. When total_exact is false, total counts only verified, orderable jobs and other retained records could not be attributed or ordered. archived_review reads one exact archived child job_id for this accepted principal, including unresolved result delivery, without unarchiving or resending. A running or held job is refused with the reason; stop it first. These are logged with your agent id.", seam.JobOutputQueryBytes, seam.JobOutputQueryParts),
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{
			"action":{"type":"string","enum":["list","status","output","cancel","archive","unarchive","delete","archived","archived_review"]},
			"job_id":{"type":"string","minLength":1},"job_attempt_id":{"type":"string","minLength":1},
			"cursor":{"description":"Opaque string for list; nonnegative integer byte offset for output.","oneOf":[{"type":"string"},{"type":"integer","minimum":0}]},
			"limit":{"type":"integer","minimum":1,"maximum":100},
			"max_bytes":{"type":"integer","minimum":1,"maximum":%d}
		},"required":["action"],"additionalProperties":false}`, seam.JobOutputQueryBytes)),
	}
}
