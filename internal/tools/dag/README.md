# Jobs system

Prime normally starts a job with `dag` action `spec_submit`. The normal host
registry advertises this tool to agent providers, including native host-tool
dispatch. It calls the same durable Jobs authority and creates the same runs
shown by the human Jobs interface. Human entry is optional.

Use `standing_agent` action `list` to find the actual standing-agent IDs.
Provide a title and tasks with a unique key, an agent, instructions and a
`depends_on` list. Empty lists are roots. Independent roots can run in parallel;
a dependent starts after every named predecessor succeeds and receives their
actual results and, in a git workspace, their committed code (see below). This
supports sequencing, fan-out and fan-in in one submission.

```json
{
  "action": "spec_submit",
  "title": "Inspect and combine",
  "tasks": [
    {"key":"a","standing_agent_id":"<actual-agent-id>","instructions":"Inspect A and report the result.","depends_on":[]},
    {"key":"b","standing_agent_id":"<actual-agent-id>","instructions":"Inspect B and report the result.","depends_on":[]},
    {"key":"combine","standing_agent_id":"<actual-agent-id>","instructions":"Combine the supplied predecessor results.","depends_on":["a","b"]}
  ]
}
```

A task's route is chosen in this order: its own `route_model` or
`model_binding_id`; else the top-level `route_model` of `spec_submit` (the run
default, so a run on one model names it once instead of once per task); else the
calling parent's accepted account, route, payer, model and execution mode. A
`route_model` from `introspect` action `list_models` selects another task
destination; `{"pool_id":…}` names a saved route pool. The host qualifies current
resource generations without changing that selection. Existing binding IDs
remain available for binding-based work. The selected GUI panel never chooses
the parent or result destination.

Submission returns a run receipt. Use `status` with its `run_id` to observe task
attempts, dependencies and actual results. `cancel` and `retry` take `run_id` and
the `task_id` from status and act on the task's current attempt (an
`expected_attempt_id` is accepted as a hint only; the host logs `DAG control
resolved current attempt` when it differs). `stop_run` takes the selected `run_id`
alone, with no revision. `cancel` and `stop_run` act at once: the live workers are
asked to stop first (the control's `dag.control` unit event records
`stop_path=act_first` and the child counts; `DAG stop delivered to attempt` is
logged per attempt) and the saved record follows; if another job's file write
holds the jobs store at that moment (usually the stopped worker's own job), the
save waits for it rather than failing (log `DAG control fence waited for another
job write`). A repeat is a success with the
disposition `already_stopping`, `already_cancelling` or `already_terminal`. A retry
queues a fresh attempt after failure, cancellation, interruption or a child that
never started. `retry_queued` confirms the saved request. Use `status` to see the
attempt start, or `cancel` or `stop_run` to stop it while it prepares. Retrying a
task in a stopped run reopens it when the host reserves the new attempt. Retry and every
ruling are open to the agent
that submitted the run, to every agent above it in the spawn chain up to Prime,
and to the operator; a worker cannot rule on its own hold. Inspect status after
requesting Stop; a request receipt alone is not an observed cancellation outcome.

Background exec commands use `exec` with `background=true`, with retained
output/status/cancellation through the separate `jobs` tool. They are not the
Jobs system and do not replace dependency orchestration.

## Worker reports and worktrees

A task ends when its worker calls the `task_complete` tool with its `report`, not
when a turn ends. The host gives that tool to every Jobs worker and to no one
else; no agent's tool list or permission tier takes it away, and a second call in
the same attempt replaces the report. A reviewer finishes with `log_verdict`
instead. `log_suggested` (`text`, up to 4096 bytes) notes what should happen
next. Both are stored on the worker attempt in the job file and appear in
`status` under the attempt's `reports`, and in the Board run view.

A turn that ends normally without finishing the task leaves it `running`, and the
host starts another turn in the same worker conversation, on the same route, model
and effort. Its input is a host message that says the task is still open, or, when
something is queued for the worker, that input instead. An answer to a `task_hold`
that came after the turn had ended goes with the queued input. No turn starts after
a cancel or `stop_run`, while the run's goal is paused or stopped, or while a
`task_hold` is open; a failed or interrupted turn ends the attempt as before. A
restart between two turns goes on with the next one.

A saved report finishes the task however the closing message after it ends: the
provider fails, the stream is lost, a limit holds it, Gormlin restarts, or a Stop
comes after the report. A Stop or cancel that came first wins: `task_complete` and
`log_verdict` are then refused.

Two limits end an attempt that does not finish. `max_turns`, an optional integer
per task (1 to 100), caps the attempt's turns, the first included; 1 means a single
turn. Three turns in a row without a successful tool call end it with or without
`max_turns`. Either way the task is `failed` with cause `not_finished`, dependents
do not start, and the worktree, commits and conversation stay; `retry` and a route
pool's next member work as after any failure.

The parent and the dependents get one result per attempt, when it ends: the
`task_complete` report, the final message of the turn that called it and, if that
turn did nothing but call it, the final message of the turn before. `status` shows
`turn` and, when set, `max_turns`. The host logs `DAG worker turn judged` for every
ended turn (`decision`, `turn`, `max_turns`, `ended_by`, `turns_without_progress`)
and `jobs task goes on` when it starts the next one.

When the run workspace is a git repository, each worker attempt edits in its own
git worktree and branch, in the folder beside the
Gormlin data root named `<data root>-worktrees/<run>/<task>` (outside the data
root, which the agent sandbox protects). `status` shows it as the attempt's `worktree`.
A root task's branch starts at the run base commit. A dependent's branch starts
from its predecessors' code: with one predecessor, at the tip of that
predecessor's branch; with several, at the run base merged with each
predecessor's branch tip in `depends_on` order. Only committed work flows;
a predecessor's uncommitted files do not. A predecessor with no commits adds
nothing. A reviewer task (which depends on the task it reviews) therefore sees
that task's code. If two predecessors' branches conflict, no worktree is made: the
dependent is held with reason `dependency_merge_conflict`. The host notifies the
owning orchestrator with the exact run, task and hold. The attributed goal's
current target owns a goal-attributed conflict while the goal is active. For
other runs the submitting
conversation or its current committed successor owns it. The operator can
observe the hold in Jobs and can still stop the run. The repository's
`CLAUDE.md` and `AGENTS.md`, when the checkout has them and git ignores them,
are copied into each new worktree. At task
end the branch is offered as the task's one review changeset, against the run
base, so a dependent's changeset includes the predecessor code its branch
carries; a dependent that added nothing of its own offers none. Landing a
predecessor and its dependent in either order applies each change once. Approving it
commits the approved files to the task branch and merges that branch onto the
base branch. A conflict is reported as `ERR-REVIEW-CONFLICT` naming the files,
nothing is merged, and the worktree stays. The worktree is removed after a
successful landing; the branch stays.

## Resolving a fan-in hold

1. Call `merge_conflict_read` with the notice's `run_id`, `task_id` and
   `hold_id`. Use the returned repository, ordered predecessor snapshot,
   `pair.into_commit`, `pair.predecessor_tip` and conflict files. The read
   reconstructs a synthetic prefix when needed.
2. Resolve the exact pair in an isolated checkout. Keep the full resolution
   commit reachable locally on its own branch. Both pair commits must be its
   ancestors. Leave predecessor refs in place.
3. Call `merge_conflict_resolve` with the same IDs plus `into_commit`,
   `predecessor_tip` and `resolution_commit`. An outcome of `start_ready`
   records the start for normal admission. If it returns `next_conflict`,
   read the `next_hold_id` and repeat for that pair. Use status to observe
   the admitted attempt. Its `attempt_admitted` log names the resolution receipt.
4. If read reports a `reconstruction_error` for a moved ref or resolve
   reports moved or changed inputs, call `merge_conflict_refresh` with the
   same IDs. This checks all current predecessor tips once. It either reports
   `start_ready` or returns a fresh `next_conflict` with its own notice.
   A missing predecessor with no recorded empty discard prevents a refresh.
   Restore the intended ref before trying again. If refs move after a
   resolution and before admission, the executor performs that same check and
   supersedes the old hold. A run that was stopped cannot use its old hold.

## Reviewer tasks and escalation

A task whose spec has `reviews: <key>` (the key must also be in its
`depends_on`; each task has at most one reviewer) is that task's reviewer. It
judges the reviewed task's result and ends with `log_verdict` (`decision`
accept or reject; `text` is the reasons, required for a reject; one verdict per
reviewer attempt). A reviewer that finishes without a verdict is not an approval: it holds
(`review_no_verdict`) and so do the tasks behind it.

When the reviewer's attempt completes with a reject, the host acts once:

- Pool task: the reviewed task gets a new attempt, told the reasons, on the
  pool's cheapest member at or above one level higher (no decision model runs;
  a pool with no member that high holds it). At most two steps above the
  original attempt's level (the level the decision model picked is stored on
  each attempt as `level`). When that attempt completes, the reviewer runs
  again over the new result.
- Pinned model (no pool), an exhausted ladder, or an unknown level: the
  reviewed task and its reviewer hold with the reasons (`review_held`); the pin
  is never overridden.
- Tasks downstream of the reviewer, and of the reviewed task while its review
  is unsettled, are not readied until the reviewer's result is accepted, so
  make tasks that need approved output depend on the reviewer.

Receipts: the escalated attempt carries `escalation` (reviewer task/attempt,
`from_level` to `to_level`, account, model, reasons summary); the reviewer's
attempt carries `review_verdict` with the host's `outcome`; the run log has
`review_verdict`, `review_rejected`, `review_escalated`, `review_held`; the
debug log marks each with `receipt=true`. Board and Jobs show the level, the
escalation, the verdict and the hold reason on the task and attempt.

### Ruling on a review hold

A task held by a reviewer's verdict (reviewed task rejected, or a reviewer with
no verdict) carries `review_hold` in `status` and in Board and Jobs: the host's
`summary` ("Held: reviewer rejected (3 attempts) · first reason"), the `actions`
it accepts and its `retry_choices`. Agents escalate to the person only the
holds they cannot handle themselves: the agent that submitted the run (calling
from that conversation or its context-rollover successor), and every agent above
it in the spawn chain up to Prime, rule on the run's holds through the dag tool,
with `text` as the reason (optional; over 4096 bytes it is cut and logged, never
refused). Any other agent, including the run's workers, is refused with a typed
`review_hold_not_parent` error naming the hold summary and who may rule. The
operator rules on
any run from the Board stuck-run card or the Jobs task details. The rulings are:

- `accept_anyway`: records an accept ruling; the reviewer completes and
  dependents proceed.
- `retry_at` with `retry_choice` (`member:<n>` for a pool member, `pinned` for the
  task's own model, `rerun` for a silent reviewer): one more attempt there,
  told the reasons, bypassing the two-step bound; the reviewer then judges it.
  For `rerun`, a `retry_queued` receipt means the reviewer rerun was saved.
  The executor starts it when ready. Cancel or Stop can end the queued rerun.
- `cancel_task`: cancels the task, its reviewer and their unstarted dependents.

Each takes `run_id` and `task_id` from `status` and rules on the task's current hold. A ruling
on a task with no review hold is a success with the disposition `no_review_hold`. Every ruling
writes `operator_ruling` on the attempt (action; actor `operator` or
`parent_agent` with that agent's `conversation_id` and `standing_agent_id`;
`ruling_reason`; time), an `operator_*` run-log event and a `receipt=true`
debug line with `ruled_by` and the reason's length; a retry also writes an
`escalation` receipt with the actor.

- `rule_hold` (run_id, task_id, text optional): answers a worker's current open `task_hold`; `text` is what `task_hold` returns to the worker. The agent that submitted the run (or its rollover successor) and every agent above it up to Prime may; any other caller, including the worker itself, gets `worker_hold_not_parent` naming the hold and who may rule, and the hold stays open. A repeat is a success (`already_ruled`). The operator still rules in Board or Jobs. The ruling logs `DAG worker hold ruled by agent` (receipt) and the run log reads `ruling_recorded; ruled by the agent that started this run`.
