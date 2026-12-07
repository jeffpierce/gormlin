package jobs

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{
		Name: ToolName,
		Description: fmt.Sprintf("Inspect and manage background exec commands (exec background=true) and job files. To start multi-task work, use dag action=spec_submit. "+
			"list returns your jobs on this machine, 50 by default (limit up to 100); pass next_cursor to continue. "+
			"status and output take job_id and optionally job_attempt_id; when omitted, they use the job's current attempt. status reports accepted, starting, running or terminal, with the outcome once terminal; check it and the output before reporting success. "+
			"output takes cursor (a byte offset, starting at 0) and max_bytes (at most %d) and returns up to %d parts of stdout/stderr, with any gaps marked. A part that is UTF-8 text comes as text_utf8; only bytes that are not text come as data_base64. A character split between two parts of one stream is text in the part where it starts (text_includes_next_part_bytes and text_starts_in_previous_part_bytes count the bytes that crossed), so a stream's text_utf8 values joined in order are exactly its bytes. A page that would end inside its only character reads up to 64 bytes past max_bytes to finish it. Bytes of a character whose rest is not on the page come as data_base64 with utf8_fragment set, a piece of text, not binary data; the label covers only that stream's own bytes. utf8_fragment is starts_inside_a_character when the stream's own earlier bytes start that character, possibly_starts_inside_a_character when those earlier bytes cannot be seen (a gap, evicted output, or more than 64 KiB back), and possibly_ends_inside_a_character when the rest may still come (past the page or the read-ahead, or after a gap). Continuation bytes with nothing before them that they continue, and an unfinished character at the end of complete output, are binary. A gap part's gap_reason is the first loss reason recorded for the job; coverage.loss_reasons lists them all. When more follows, a page ends on a line end and the rest starts the next page; repeat from next_cursor while has_more. Recognized Windows UTF-16 text has a UTF-8 display projection and text_utf8 when valid; offsets and cursors always refer to the original bytes. "+
			"cancel takes job_id alone and stops the job at once; cancelling again, or a job already stopping or finished, also succeeds (the reply's disposition says which). Check status to see it end. Only the host that started a command can cancel it. Background commands outlive the turn that started them, and a restart never reruns them. "+
			"archive (job_id) moves a finished job of any kind (command, DAG run, goal, child) out of the active view, unarchive brings it back, and delete removes it and its log for good, including one a goal used (the goal keeps its own record and lists the job by id); a running or held job is refused until it is stopped. Archive also refuses a command job whose result has not reached its conversation. "+
			"archived lists archived jobs newest first (next_cursor, limit up to 100); total_exact=false means total counts only the jobs that could be ordered. "+
			"archived_review reads one archived child job, including results not yet delivered, without unarchiving it. "+
			"held_results lists held job-result ids and parent coordinates for your principal on this machine. Prime or an agent with full authority from its own turn may resolve one with held_result_resolve (result_id, choice=deliver|dismiss). deliver queues the result as an ordinary inbox item and wakes the parent; the receipt records that you accepted a possible duplicate wake because the original wake outcome is unknown. Ended parents are dismissed automatically. ", seam.JobOutputQueryBytes, seam.JobOutputQueryParts),
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{
			"action":{"type":"string","enum":["list","status","output","cancel","archive","unarchive","delete","archived","archived_review","held_results","held_result_resolve"]},
			"job_id":{"type":"string","minLength":1},"job_attempt_id":{"type":"string","minLength":1},
			"result_id":{"type":"string","minLength":1},"choice":{"type":"string","enum":["deliver","dismiss"]},
			"cursor":{"description":"Opaque string for list; nonnegative integer byte offset for output.","oneOf":[{"type":"string"},{"type":"integer","minimum":0}]},
			"limit":{"type":"integer","minimum":1,"maximum":100},
			"max_bytes":{"type":"integer","minimum":1,"maximum":%d}
		},"required":["action"],"additionalProperties":false}`, seam.JobOutputQueryBytes)),
	}
}
