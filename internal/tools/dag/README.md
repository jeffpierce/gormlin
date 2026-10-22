# Jobs system

Prime normally starts a job with `dag` action `spec_submit`. The normal host
registry advertises this tool to agent providers, including native host-tool
dispatch. It calls the same durable Jobs authority and creates the same runs
shown by the human Jobs interface. Human entry is optional.

Use `standing_agent` action `list` to find the actual standing-agent IDs.
Provide a title and tasks with a unique key, an agent, instructions and a
`depends_on` list. Empty lists are roots. Independent roots can run in parallel;
a dependent starts after every named predecessor succeeds and receives their
actual results. This supports sequencing, fan-out and fan-in in one submission.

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

Omitting a task's route/model preserves the calling parent's accepted account,
route, payer, model and execution mode. An explicit `route_model` from
`provider_models` selects another task destination. The host qualifies current
resource generations without changing that selection. Existing binding IDs
remain available for binding-based work. The selected GUI panel never chooses
the parent or result destination.

Submission returns a run receipt. Use `status` with its `run_id` to observe task
attempts, dependencies and actual results. `cancel` and `retry` require the
current `task_id` and `expected_attempt_id` returned by status. A retry creates
a separate attempt after a source-backed failed/cancelled outcome. `stop_run`
requires the selected run's current revision as `expected_run_revision`.
Inspect status after requesting Stop; a request receipt alone is not an
observed cancellation outcome.

Background exec commands use `exec` with `background=true`, with retained
output/status/cancellation through the separate `jobs` tool. They are not the
Jobs system and do not replace dependency orchestration.

The authoritative execution contract is
[dag-execution.v1.md](../../../contracts/catalog/dag-execution.v1.md).
