import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

// Each row menu offers only what can be done to that row right now: an action that does not apply in the row's
// state is absent (never greyed), and destructive actions come last.
const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/rowMenuExports.ts', import.meta.url)), formats: ['es'], fileName: 'rowmenu' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((item) => item.type === 'chunk' && item.isEntry);
const m = await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const keys = (items) => items.map((item) => item.key);
const labels = (items) => items.map((item) => item.label);
const lastIsDanger = (items) => { const danger = items.filter((item) => item.group === 'danger'); return danger.length === 0 || items.slice(-danger.length).every((item) => item.group === 'danger'); };

const run = (state, extra = {}) => ({ run_id: `run-${state}`, sequence: 1, title: `Run ${state}`, state, revision: 3, stop_requested: false,
  parent: { conversation_id: 'conv-parent', standing_agent_id: 'agent:prime:main' }, created_at: '2026-11-15T10:00:00Z', ...(state === 'completed' ? { ended_at: '2026-11-15T10:05:00Z' } : {}), progress: { total: 2, completed: 1, active: 1, held: 0, failed: 0, cancelled: 0, pending: 0, interrupted: 0 }, ...extra });
const job = (state, outcome) => ({ job_id: `job-${state}`, job_attempt_id: 'a1', state, outcome, control_revision: 2, cancel_requested: false,
  created_at: '2026-11-15T10:00:00Z', updated_at: '2026-11-15T10:01:00Z', command: { command: 'go', args: ['test', './...'] }, producer: { conversation_id: 'conv-cmd', tool_call_id: '' } });
const facts = (extra = {}) => ({ recent: false, fileBusy: false, setupStale: false, goalActions: true, fileActions: true, confirming: false, opening: false, ...extra });

test('a running run on the Board: show it, its parent, copy its id, and Stop run last', { timeout: 60000 }, () => {
  const items = m.boardRowMenu(m.dagRunRow(run('running')), facts());
  assert.deepEqual(keys(items), ['show_run', 'open_conversation', 'copy_run_id', 'stop']);
  assert.deepEqual(labels(items), ['Show run details', 'Open parent conversation', 'Copy run ID', 'Stop run']);
  assert.equal(items.at(-1).group, 'danger');
  // Stop acts at once and a repeat is a success, so neither a pending Stop, a requested one nor a stale setup hides it.
  assert.ok(keys(m.boardRowMenu(m.dagRunRow(run('running')), facts({ pending: 'stop' }))).includes('stop'), 'Stop stays while a stop is pending');
  assert.ok(keys(m.boardRowMenu(m.dagRunRow(run('running', { stop_requested: true })), facts())).includes('stop'), 'Stop stays once requested');
  assert.ok(!keys(m.boardRowMenu(m.dagRunRow(run('completed')), facts())).includes('stop'), 'a finished run has nothing to stop');
});

test('a finished run in Recent jobs: Archive and Delete as its buttons offer them, no Stop', () => {
  const items = m.boardRowMenu(m.dagRunRow(run('completed')), facts({ recent: true }));
  assert.deepEqual(keys(items), ['show_run', 'open_conversation', 'archive', 'copy_run_id', 'delete']);
  assert.equal(items.at(-1).label, 'Delete…');
  for (const blocked of [{ fileBusy: true }, { confirming: true }, { setupStale: true }, { fileActions: false }])
    assert.deepEqual(keys(m.boardRowMenu(m.dagRunRow(run('completed')), facts({ recent: true, ...blocked }))), ['show_run', 'open_conversation', 'copy_run_id'], JSON.stringify(blocked));
  assert.ok(!keys(m.boardRowMenu(m.dagRunRow(run('completed')), facts({ recent: true, opening: true }))).includes('open_conversation'), 'no Open while opening');
});

test('a running command job: its conversation, ids, the command, and Stop command', () => {
  const items = m.boardRowMenu(m.jobRow(job('running')), facts());
  assert.deepEqual(keys(items), ['open_conversation', 'copy_job_id', 'copy_command', 'stop']);
  assert.equal(items.at(-1).label, 'Stop command');
  assert.equal(items.find((item) => item.key === 'copy_command').actedOn, 'job-running', 'the receipt carries the id, not the command text');
});

// Stop stays offered while a turn is already stopping: a repeat Stop is a success
// (already_stopping), never hidden or refused (gormlin:152, phase 1).
test('an active conversation turn: Stop is offered while running and while already stopping', () => {
  const ops = (state) => [{ operation_id: `op-${state}`, conversation_id: 'conv-tab', standing_agent_id: 'agent:prime:main', state, accepted_at: '2026-11-15T10:00:00Z' }];
  assert.deepEqual(keys(m.boardRowMenu(m.conversationRows(ops('running'), [], new Set())[0], facts())), ['open_conversation', 'stop']);
  assert.deepEqual(keys(m.boardRowMenu(m.conversationRows(ops('cancelling'), [], new Set())[0], facts())), ['open_conversation', 'stop']);
});

test('a goal row offers Pause while active and Resume while paused, never both', () => {
  const goalRow = (state) => m.goalRow({
    goal_id: 'goal-1', revision: 1, state, spec: { objective: 'Goal', steps: [{ text: 'Verify build', status: 'in_progress' }] },
    progress: [{ summary: 'Build verified' }], target: { current: { conversation_id: 'c' } },
  }, { conversation_id: 'c', standing_agent_id: 'a' });
  const active = goalRow('active');
  assert.equal(active.task, 'Build verified');
  assert.equal(active.goal.latestProgress, 'Build verified');
  assert.equal(active.goal.steps[0].text, 'Verify build');
  assert.deepEqual(keys(m.boardRowMenu(goalRow('active'), facts())), ['open_conversation', 'pause_goal', 'stop']);
  assert.deepEqual(keys(m.boardRowMenu(goalRow('paused'), facts())), ['open_conversation', 'resume_goal', 'stop']);
  assert.deepEqual(keys(m.boardRowMenu(goalRow('active'), facts({ pending: 'pause' }))), ['open_conversation', 'pause_goal', 'stop'], 'a pending pause does not hide Pause, Resume or Stop');
});

test('an archived job: Unarchive and Delete unless busy or confirming, its parent, and its id', () => {
  const archived = (extra = {}) => ({ kind: 'dag', id: 'run-9', ownerConversationId: 'conv-parent', busy: false, setupStale: false, confirming: false, opening: false, ...extra });
  assert.deepEqual(keys(m.archivedRowMenu(archived())), ['open_parent', 'unarchive', 'copy_id', 'delete']);
  assert.equal(m.archivedRowMenu(archived()).find((item) => item.key === 'copy_id').label, 'Copy run ID');
  assert.deepEqual(keys(m.archivedRowMenu(archived({ busy: true, ownerConversationId: '' }))), ['copy_id']);
});

const attempt = (state, extra = {}) => ({ attempt_id: `att-${state}`, ordinal: 1, state, work_origin_id: 'w', child: { conversation_id: `child-${state}`, standing_agent_id: 'agent:worker' },
  child_receipt_id: 'r', config_revision: 1, operation_id: `op-${state}`, results: [], dependencies: [], cancel_requested: false, created_at: '2026-11-15T10:00:00Z', ...extra });
const task = (state, attemptExtra = {}) => ({ task_id: `task-${state}`, state, spec: { key: state, title: `Task ${state}`, standing_agent_id: 'agent:worker', instructions: '', depends_on: [] },
  current_attempt_id: `att-${state}`, attempts: [attempt(state, attemptExtra)] });
const snapshot = (tasks) => ({ ...run('running'), tasks, logs: [], logs_pruned_through: 0 });
const taskFacts = (t, extra = {}) => {
  const controls = m.taskControls({ task: t });
  return { task: t, selected: false, canCancel: controls.canCancel, canRetry: controls.canRetry, hasHold: false, opening: false, canReview: true, ...extra };
};

test('a running task with a live worker: open its conversation, steer it, copy ids, Cancel task last; no Retry', () => {
  const t = task('running');
  const items = m.taskRowMenu(taskFacts(t));
  assert.deepEqual(keys(items), ['show_details', 'open_conversation', 'steer', 'copy_task_id', 'copy_attempt_id', 'copy_operation_id', 'cancel']);
  assert.deepEqual(labels(items).slice(0, 3), ['Show details', 'Open worker conversation', 'Steer worker…']);
  assert.ok(lastIsDanger(items));
  assert.ok(!keys(m.taskRowMenu(taskFacts(t, { selected: true }))).includes('show_details'), 'the selected task already shows its details');
  assert.ok(keys(m.taskRowMenu(taskFacts(task('running', { cancel_requested: true })))).includes('cancel'), 'Cancel stays after one was requested: a repeat is a success');
  assert.ok(!keys(m.taskRowMenu(taskFacts(task('running', { cancel_requested: true })))).includes('steer'), 'no Steer once a cancel is requested');
});

test('a failed task offers Start fresh retry and no Cancel or Steer; a completed one only opens and copies', () => {
  assert.deepEqual(keys(m.taskRowMenu(taskFacts(task('failed')))), ['show_details', 'open_conversation', 'retry', 'copy_task_id', 'copy_attempt_id', 'copy_operation_id']);
  assert.deepEqual(keys(m.taskRowMenu(taskFacts(task('completed')))), ['show_details', 'open_conversation', 'copy_task_id', 'copy_attempt_id', 'copy_operation_id']);
});

test('an interrupted task offers Retry interrupted attempt directly, also on a stopped run', () => {
  const items = m.taskRowMenu(taskFacts(task('interrupted')));
  assert.equal(items.find((item) => item.key === 'retry')?.label, 'Retry interrupted attempt');
  const stopped = m.taskControls({ task: { ...task('interrupted'), state: 'cancelled', reason: 'run_stopped_after_interruption' } });
  assert.equal(stopped.canRetry, true, 'a task a Stop cancelled is retried, which reopens the run');
  assert.equal(stopped.canCancel, false);
  const released = task('interrupted', { results: [{ result_id: 'r', receipt_id: 'r', outcome: 'interrupted', source: { kind: 'ordinary_local_abandon', operation_id: 'op-interrupted', receipt_id: 'rel' } }] });
  assert.equal(m.taskRowMenu(taskFacts(released)).find((item) => item.key === 'retry')?.label,
    'Retry (outcome unknown, effects may repeat)');
});

test('a task with an offered change offers Review change only where the surface can open it', () => {
  const offered = task('completed', { worktree: { branch: 'b', path: 'p', state: 'offered', proposal_id: 'prop-1' } });
  const items = m.taskRowMenu(taskFacts(offered, { logPath: 'C:/logs/run.jsonl' }));
  assert.deepEqual(keys(items), ['show_details', 'open_conversation', 'review_change', 'copy_task_id', 'copy_attempt_id', 'copy_operation_id', 'copy_log_path']);
  assert.equal(items.find((item) => item.key === 'review_change').actedOn, 'prop-1');
  assert.ok(!keys(m.taskRowMenu(taskFacts(offered, { canReview: false }))).includes('review_change'));
});

test('a held task with an open worker hold offers both Rule on hold and Cancel task (the host cancels a held attempt)', () => {
  const t = task('held');
  const run1 = snapshot([t]);
  const hold = { run_id: run1.run_id, task_id: t.task_id, attempt_id: t.current_attempt_id, state: 'open' };
  const hasHold = m.taskHasActiveHold(run1, t, [hold]);
  assert.equal(hasHold, true);
  const items = m.taskRowMenu(taskFacts(t, { hasHold }));
  assert.ok(keys(items).includes('rule'));
  assert.ok(keys(items).includes('cancel'));
  assert.equal(m.taskHasActiveHold(run1, t, [{ ...hold, state: 'released' }]), false);
});

test('an agent lane: its worker conversation, its task in Jobs, Steer and Stop task while live', () => {
  const live = attempt('running');
  const lane = (extra = {}) => ({ agentId: 'agent:worker', childId: 'child-running', parentOnly: false, opening: false, taskId: 'task-running', attempt: live, canStop: true, canDismiss: false, ...extra });
  assert.deepEqual(keys(m.laneMenu(lane())), ['open_conversation', 'show_task', 'steer', 'copy_task_id', 'copy_attempt_id', 'copy_operation_id', 'stop']);
  assert.ok(!keys(m.laneMenu(lane({ canStop: false }))).includes('stop'));
  assert.deepEqual(keys(m.laneMenu({ agentId: 'agent:prime:main', parentOnly: true, parentConversationId: 'conv-parent', opening: false, canStop: false, canDismiss: true })), ['open_parent', 'dismiss']);
});

test('a run in the Jobs list: Open run unless open, its parent, its id, and Stop run only when the surface Stop applies', () => {
  assert.deepEqual(keys(m.runRowMenu({ runId: 'r', open: false, parentConversationId: 'p', canStop: false })), ['open_run', 'open_parent', 'copy_run_id']);
  const selected = m.runRowMenu({ runId: 'r', open: true, parentConversationId: 'p', canStop: true });
  assert.deepEqual(keys(selected), ['open_parent', 'copy_run_id', 'stop_run']);
  assert.equal(selected.at(-1).group, 'danger');
});

test('a worker hold: the rulings it offers now, its run and conversation, its id', () => {
  const hold = { hold_id: 'h1', run_id: 'r', task_id: 't', attempt_id: 'a', state: 'open', child: { conversation_id: 'child' }, can_reply: true, can_approve: true, can_cancel: true, proposal: { proposal_id: 'p' } };
  const items = m.holdMenu({ hold, canShowRun: true, canOpenConversation: true });
  assert.deepEqual(keys(items), ['reply', 'approve', 'show_run', 'open_conversation', 'copy_hold_id', 'cancel_task']);
  assert.ok(lastIsDanger(items));
  assert.ok(!keys(m.holdMenu({ hold: { ...hold, proposal: undefined }, canShowRun: false, canOpenConversation: false })).includes('approve'), 'no Approve without a stored proposal');
});

test('a review hold: one Retry per offered level, Accept anyway, Cancel task last', () => {
  const t = { ...task('held'), review_hold: { kind: 'review', attempts: 1, cause: 'c', summary: 's', actions: ['accept_anyway', 'retry_at', 'cancel_task'], retry_choices: [{ id: 'same', label: 'the same level' }, { id: 'up', label: 'a stronger model' }] } };
  const items = m.orderRowMenu(m.reviewHoldMenu(t));
  assert.deepEqual(keys(items), ['accept_anyway', 'retry_at:same', 'retry_at:up', 'copy_task_id', 'cancel_task']);
  assert.equal(items[1].label, 'Retry at the same level');
});

test('a ceiling ruling: raise and send once while parked, cancel while parked or ready, nothing while a ruling is in flight', () => {
  const park = (state, extra = {}) => m.parkMenu({ parkId: 'park-1', state, locked: false, raisable: true, conversationId: 'conv', ...extra });
  assert.deepEqual(keys(park('parked')), ['raise', 'send_once', 'open_conversation', 'copy_id', 'cancel']);
  assert.deepEqual(keys(park('ready')), ['open_conversation', 'copy_id', 'cancel']);
  assert.deepEqual(keys(park('resuming')), ['open_conversation', 'copy_id']);
  assert.deepEqual(keys(park('parked', { locked: true })), ['open_conversation', 'copy_id']);
  assert.ok(!keys(park('parked', { raisable: false })).includes('raise'));
});

test('a command job: Show output unless shown, ids and command, Cancel command only for the selected cancellable job', () => {
  assert.deepEqual(keys(m.commandJobMenu({ jobId: 'j', selected: false, hasCommand: true, canCancel: true })), ['show_output', 'copy_job_id', 'copy_command']);
  assert.deepEqual(keys(m.commandJobMenu({ jobId: 'j', selected: true, hasCommand: true, canCancel: true })), ['copy_job_id', 'copy_command', 'cancel']);
  assert.deepEqual(keys(m.commandJobMenu({ jobId: 'j', selected: true, hasCommand: false, canCancel: false })), ['copy_job_id']);
});

test('ordering keeps the given order and moves destructive items last', () => {
  const ordered = m.orderRowMenu([{ key: 'stop', group: 'danger' }, { key: 'open', group: 'open' }, { key: 'copy', group: 'copy' }]);
  assert.deepEqual(keys(ordered), ['open', 'copy', 'stop']);
});
