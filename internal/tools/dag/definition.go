// Package dag exposes the Jobs system through the shared durable DAG authority.
package dag

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const routeSchema = `{"anyOf":[{"type":"object","description":"A saved route pool by id; the host picks the pool member when the task is admitted","properties":{"pool_id":{"type":"string"}},"required":["pool_id"],"additionalProperties":false},{"type":"object","properties":{
 "account_id":{"type":"string"},"route_instance_id":{"type":"string"},"route_type_id":{"type":"string"},
 "route_generation":{"type":"integer"},"credential_reference_id":{"type":"string"},"credential_generation":{"type":"integer"},
 "configuration_revision":{"type":"integer"},"billing_lane_id":{"type":"string"},"vendor_model_id":{"type":"string"},
 "execution_mode":{"type":"string","enum":["ordinary","native_agent"]},"observation_id":{"type":"string"},"explicit_unverified":{"type":"boolean"}
 },"required":["account_id","route_instance_id","route_type_id","billing_lane_id","vendor_model_id","execution_mode"],"additionalProperties":false}]}`

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "dag", Description: "Submit and manage jobs through the Jobs system. Prime normally starts a job with action=spec_submit, title and tasks. Each task has a unique key, title, standing_agent_id, instructions and depends_on (task keys); roots have an empty depends_on list. The Jobs system executes independent roots in parallel and starts each dependent only after ALL its predecessors succeed, passing their actual results. Use agents action=list to find agents. Set a task's optional effort to a native effort/thinking token supported by its model; omit it to inherit the agent and Admin defaults. Omit each task's route_model to preserve this accepted parent's exact account/route/payer/model/mode; supply a choice from introspect action=list_models to select a different task model or account. A task may instead name a saved route pool with route_model holding only a pool_id; the host then picks the pool member for each attempt. The host refreshes volatile route facts, preserving the selected destination. model_binding_id supports existing binding-based work. This tool never uses the currently selected tab as parent. Submission returns a retained run receipt, not completion. status with run_id returns a COMPACT view: run header, then per task key, task_id, state, current_attempt_id, outcome/cause, the attempt's log_completed/log_suggested text (bounded), review_hold, and blocked (a dependency that failed, was cancelled or held, so a held run always says why); pass detail=true for the full snapshot (instructions, route models, every attempt, transition log). Omit run_id to list recent jobs. cancel/retry require run_id, task_id and expected_attempt_id from status. retry creates a new attempt after a failed or cancelled outcome; the agent that submitted the run, calling from its own conversation, may also retry its run's interrupted tasks (the retry accepts that the cut-off attempt's outcome is unknown) and the tasks of its run after a Stop, which reopens the run. stop_run requires run_id and expected_run_revision from status and requests Stop for the entire selected run; a stopped run starts nothing by itself. Inspect status afterwards for actual outcomes. Human Jobs entry is optional. A worker reports on its own task with log_completed (text: what it finished) and log_suggested (text: what it suggests next); both are stored on the job and appear in status. A task with reviews=<key of another task it also lists in depends_on> is that task's reviewer: it judges the reviewed task's result and ends with log_verdict (decision accept or reject, text = the reasons; one verdict per attempt). A reject on a task that runs on a route pool sends the reviewed task to a new attempt one level up the pool (told the reasons), at most two levels above its original level, then the reviewer judges again; on a pinned-model task, or when the ladder is exhausted, the reviewed task holds for the operator with the reasons. Make tasks that need approved output depend on the reviewer. A task held by a reviewer shows review_hold in status (its summary, actions and retry_choices). The agent that submitted the run, calling from its own conversation, may rule on that run's review holds: accept_anyway, retry_at (retry_choice from review_hold.retry_choices) or cancel_task, with run_id, task_id and expected_attempt_id from status and text = the reason for the ruling (required; for example what you fixed and how you verified it). Rule on a hold you can settle yourself; report it to the operator only when you cannot. Any other agent, including the run's workers, is refused with a typed error naming the hold; the operator can always rule in Board or Jobs. When the run workspace is a git repository, each worker edits in its own git worktree and branch; at task end the branch is offered as one review changeset and landing it merges it onto the base branch. Background exec commands (exec background=true; jobs status/output/cancel) are separate from the Jobs system.",
		InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{
 "action":{"type":"string","enum":["spec_submit","status","cancel","retry","stop_run","accept_anyway","retry_at","cancel_task","log_completed","log_suggested","log_verdict"],"description":"log_verdict is for a reviewer task only"},
 "decision":{"type":"string","enum":["accept","reject"]},
 "retry_choice":{"type":"string","maxLength":64},
 "text":{"type":"string","maxLength":4096,"description":"log_completed/log_suggested: the report; log_verdict: the reasons; accept_anyway/retry_at/cancel_task: the reason for the ruling"},
 "title":{"type":"string","maxLength":200},"tasks":{"type":"array","minItems":1,"items":{
 "type":"object","properties":{"key":{"type":"string","maxLength":64},"title":{"type":"string","maxLength":200},
 "standing_agent_id":{"type":"string"},"model_binding_id":{"type":"string"},"route_model":%s,
 "instructions":{"type":"string"},"effort":{"type":"string","maxLength":128},"depends_on":{"type":"array","items":{"type":"string"}},"reviews":{"type":"string","maxLength":64}},
 "required":["key","standing_agent_id","instructions","depends_on"],"additionalProperties":false}},
 "run_id":{"type":"string"},"task_id":{"type":"string"},"expected_attempt_id":{"type":"string"},
 "expected_run_revision":{"type":"integer","minimum":1},"before_sequence":{"type":"integer","minimum":0},
 "limit":{"type":"integer","minimum":1,"maximum":100},"detail":{"type":"boolean","description":"status with run_id: return the full snapshot instead of the compact view"}
 },"required":["action"],"additionalProperties":false}`, routeSchema))}
}
