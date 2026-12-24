/** Plain-language causes for the host's machine reason codes; the raw code stays in the element's title (technical details). */
const REASONS: Readonly<Record<string, string>> = {
  operation_cancelled: 'Cancelled before it finished',
  run_stopped_before_admission: 'The run was stopped before this task started',
  run_stopped_while_held: 'The run was stopped while this task was held; nothing was running',
  run_stopped_after_interruption: 'The run was stopped after this task stopped; nothing was running',
  cleanup_or_output_unconfirmed: 'Its provider connection ended before the result was received',
  gormlin_restarted_child_unfinished: 'Gormlin was closed while it was running',
  cancelled_while_held: 'Cancelled while it was held; nothing was running',
  cancel_requested_group_stopped: 'Stopped together with its group',
  job_cancelled_group_stopped: 'Stopped together with its group',
  cancelled_before_creation: 'Cancelled before it was created',
  operator_stop: 'Stopped by you',
  operator_wait: 'Waiting for your answer',
  local_cancel_requested: 'Cancel requested',
  retry_queued: 'Waiting to start a new attempt',
  worktree_add: 'Its git worktree could not be made; retry the task or cancel it',
  retry_worktree_unconfirmed: 'Retry held because the worktree could not be confirmed',
  retry_child_unconfirmed: 'Retry held because child creation could not be confirmed',
  review_rejected_escalating: 'A reviewer rejected it; a higher-level attempt is queued',
  review_rejected_exhausted: 'A reviewer rejected it and the escalation steps are used up',
  review_rejected_pinned_model: 'A reviewer rejected it; its pinned model is not escalated',
  review_rejected_level_unknown: 'A reviewer rejected it; its level is unknown, so it was not escalated',
  review_no_higher_member: 'A reviewer rejected it; its pool has no member at a higher level',
  review_no_verdict: 'The reviewer finished without a verdict',
  max_turns: 'Not finished: it used all its turns without completing the task',
  no_progress: 'Not finished: three turns in a row without a successful tool call',
  jobs_task_over: 'Not read: the task ended first. Retry the task to go on with it',
  goal_not_active: 'Waiting for the goal to be resumed',
  repository_discovery: 'Git could not determine whether the workspace can be isolated; check the host log for the cause',
  branch_discovery: 'Git could not determine the workspace branch; check the host log for the cause',
  base_commit_discovery: 'Git could not determine the workspace base commit; check the host log for the cause',
  workspace_unavailable: 'The workspace is unavailable; check the host log for the cause',
  workspace_not_directory: 'The workspace path is not a folder',
  reviewed_task_cancelled: 'The task it reviews was cancelled',
  operator_cancelled: 'Cancelled by a ruling on its review hold',
  dependency_cancelled: 'Cancelled because a task it depends on was cancelled',
  model_price_unavailable: 'Held: this model has no published price, so its money ceiling cannot measure it',
};

/** Sentence for a reason code; unknown codes lose the ERR- prefix and underscores rather than showing raw. */
export function reasonText(raw: string): string {
  const code = raw.includes(': ') ? raw.slice(raw.lastIndexOf(': ') + 2) : raw;
  const known = REASONS[code];
  if (known) return known;
  const words = code.replace(/^ERR-/, '').replace(/[_-]+/g, ' ').trim().toLowerCase();
  return words ? words[0]!.toUpperCase() + words.slice(1) : raw;
}
