---
name: jobs-dag
description: "Use dag (spec_submit, status, cancel, retry, stop_run) for multi-step work with dependencies, jobs for retained background exec commands, and subagent for single independent helpers. Load before submitting or monitoring a job."
---
# Jobs: dag, jobs, subagent

Three different things; do not mix them up.
- `dag`: the Jobs system, for sequencing, fan-out and fan-in.
- `jobs`: inspects retained background `exec` commands (`exec background:true`). Not the Jobs system.
- `subagent`: one independent conversation (`spawn`, `status`, `cancel`).

## dag
- `spec_submit` with `title` and `tasks` (1 to 32). Each task: unique `key`, `title`, `standing_agent_id`, `instructions`, `depends_on` (task keys; roots use `[]`). Find agents first; never invent an id.
- Independent roots run in parallel; a dependent starts only when ALL predecessors succeed and receives their actual results. Write instructions that stand alone: the worker sees only its instructions and predecessor results.
- Omit `route_model` to inherit your own account, route and model. Set `effort` only to a token the model supports.
- The submit reply is a receipt, not completion. Poll `status` with `run_id` (omit `run_id` to list recent runs) and read the actual task results.
- `cancel` and `retry` need `run_id`, `task_id`, and `expected_attempt_id` from the latest `status`. `retry` works only after a source-backed failed or cancelled outcome. `stop_run` needs `run_id` and `expected_run_revision`. Stale expected ids are refused; re-read status.
- The plan and project tiers refuse `spec_submit` with `ERR-TOOL-TIER-DENIED` and the reason.

## jobs
Actions: `list`, `status`, `output`, `cancel`, `archive`, `unarchive`, `delete`, `archived`. `status`, `output` and `cancel` need `job_id` and `job_attempt_id`. `output` takes a byte `cursor` (start 0) and `max_bytes`; output arrives as base64 parts with explicit gaps, so never treat a gap as empty. `archive`, `unarchive` and `delete` take `job_id` only; a running or held job is refused with the reason, so stop it first. `delete` is permanent. `ERR-JOBS-UNAVAILABLE` and `ERR-JOB-ORIGIN-MISSING` mean the host cannot answer; report them.

## subagent
`spawn` needs `standing_agent_id` and `input`. Admission is not completion: poll `status`. Never respawn to retry something uncertain. The plan and project tiers do not start subagents.

Report only observed states. "Submitted" is not "done".
