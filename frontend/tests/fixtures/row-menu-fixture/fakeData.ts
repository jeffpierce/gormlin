import type { DAGAgentSummary, DAGAttemptSnapshot, DAGHoldSnapshot, DAGRunSnapshot, DAGRunSummary, DAGTaskSnapshot } from '../../../src/bridge/generated/dag.gen';
import type { JobRecord } from '../../../src/bridge/generated/jobs.gen';
import type { ActiveWorkItem } from '../../../src/bridge/generated/globalWork.gen';
import type { PolicyParkPage } from '../../../src/bridge/generated/policyPark.gen';
import type { WorkerRosterRow } from '../../../src/bridge/workerRosterClient';

/*
 * The fixture's host state: one live run (a running task with a live worker, a failed task, a task with an
 * offered change, a held task waiting on a worker's question, a pending task), a finished run, a held run with a
 * reviewer's hold and no worker question, an active conversation turn, a running child agent, a running and a
 * finished command job, and a parked ceiling request.
 */
const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();
const PARENT = { conversation_id: 'conv-prime-0001', standing_agent_id: 'agent:prime:main' } as const;
const counts = (total: number, completed: number, active: number, held: number, failed: number) => ({ total, completed, active, held, failed, cancelled: 0, pending: total - completed - active - held - failed, interrupted: 0 });

function attempt(id: string, state: DAGAttemptSnapshot['state'], extra: Partial<DAGAttemptSnapshot> = {}): DAGAttemptSnapshot {
  return { attempt_id: `att-${id}`, ordinal: 1, state, work_origin_id: `origin-${id}`, child: { conversation_id: `conv-worker-${id}`, standing_agent_id: `agent:worker:${id}` } as DAGAttemptSnapshot['child'],
    child_receipt_id: `receipt-${id}`, config_revision: 1, operation_id: `op-${id}`, results: [], dependencies: [], cancel_requested: false, created_at: ago(6), ...extra };
}
function task(id: string, title: string, agent: string, state: DAGTaskSnapshot['state'], extra: Partial<DAGTaskSnapshot> = {}, attemptExtra: Partial<DAGAttemptSnapshot> = {}): DAGTaskSnapshot {
  return { task_id: `task-${id}`, state, spec: { key: id, title, standing_agent_id: agent, instructions: `${title}.`, depends_on: [] },
    current_attempt_id: state === 'pending' ? undefined : `att-${id}`, attempts: state === 'pending' ? [] : [attempt(id, state, attemptExtra)], ...extra };
}

export const LIVE_TASKS: readonly DAGTaskSnapshot[] = [
  task('compile', 'Compile the host', 'agent:worker:builder', 'running'),
  task('lint', 'Lint the frontend', 'agent:worker:linter', 'failed', { reason: 'worker_failed' }),
  task('parser', 'Refactor the parser', 'agent:worker:writer', 'completed', {}, { worktree: { branch: 'gormlin/parser', path: 'C:/work/parser', state: 'offered', proposal_id: 'proposal-parser-01' } }),
  task('branch', 'Pick the release branch', 'agent:worker:planner', 'held', { reason: 'operator_wait' }),
  { ...task('package', 'Package the build', 'agent:worker:builder', 'pending'), spec: { key: 'package', title: 'Package the build', standing_agent_id: 'agent:worker:builder', instructions: 'Package.', depends_on: ['compile'] } },
];
const DONE_TASKS = [task('docs', 'Refresh the docs', 'agent:worker:writer', 'completed')];
const STUCK_TASKS = [task('import', 'Import the data', 'agent:worker:importer', 'held', {
  review_hold: { kind: 'review', attempts: 2, cause: 'reviewer_rejected', summary: 'The reviewer rejected the import twice: row counts differ.', actions: ['accept_anyway', 'retry_at', 'cancel_task'],
    retry_choices: [{ id: 'same', label: 'the same model' }, { id: 'stronger', label: 'a stronger model' }] } })];

const summary = (id: string, title: string, state: DAGRunSummary['state'], progress: DAGRunSummary['progress'], minutes: number): DAGRunSummary =>
  ({ run_id: id, sequence: minutes, title, state, revision: 4, stop_requested: false, parent: PARENT as DAGRunSummary['parent'], created_at: ago(minutes), ...(state === 'completed' ? { ended_at: ago(minutes - 3) } : {}), progress });

export const RUNS: readonly DAGRunSummary[] = [
  summary('run-live-0001', 'Nightly build', 'running', counts(5, 1, 1, 1, 1), 8),
  summary('run-stuck-0002', 'Data import', 'held', counts(1, 0, 0, 1, 0), 30),
  summary('run-done-0003', 'Docs refresh', 'completed', counts(1, 1, 0, 0, 0), 90),
];
const TASKS: Readonly<Record<string, readonly DAGTaskSnapshot[]>> = { 'run-live-0001': LIVE_TASKS, 'run-stuck-0002': STUCK_TASKS, 'run-done-0003': DONE_TASKS };

export function runSnapshot(runId: string): DAGRunSnapshot | undefined {
  const run = RUNS.find((item) => item.run_id === runId);
  if (!run) return undefined;
  return { ...run, definition_digest: 'digest', parent_binding: {} as DAGRunSnapshot['parent_binding'], tasks: TASKS[runId] ?? [], logs: [], logs_pruned_through: 0,
    ...(runId === 'run-live-0001' ? { log_export: { path: 'C:/work/.gormlin/logs/run-live-0001.jsonl' } as DAGRunSnapshot['log_export'] } : {}) };
}

export const AGENTS: readonly DAGAgentSummary[] = ['builder', 'linter', 'writer', 'planner', 'importer'].map((name) => ({
  standing_agent_id: `agent:worker:${name}`, display_name: name[0].toUpperCase() + name.slice(1),
  dismissal: { allowed: name === 'writer', reason: name === 'writer' ? 'settled' : 'work_unsettled', activity_token: `token-${name}` } }));

export const HOLDS: readonly DAGHoldSnapshot[] = [{
  hold_id: 'hold-branch-01', sequence: 1, generation: 1, run_id: 'run-live-0001', task_id: 'task-branch', attempt_id: 'att-branch', work_origin_id: 'origin-branch',
  operation_id: 'op-branch', tool_call_id: 'tool-branch', child: { conversation_id: 'conv-worker-branch', standing_agent_id: 'agent:worker:planner' } as DAGHoldSnapshot['child'],
  state: 'open', question: 'Release from main or from release/0.10?', evidence: 'main has two unreviewed commits since the last tag.', order: 'Pick the branch the release is cut from.',
  proposal: { proposal_id: 'hold-proposal-01', summary: 'Cut from release/0.10.', resolution: 'Use release/0.10 and leave main for 0.11.' } as DAGHoldSnapshot['proposal'],
  created_at: ago(4), updated_at: ago(4), worker_available: true, can_reply: true, can_approve: true, can_cancel: true }];

export const OPERATIONS: readonly ActiveWorkItem[] = [{ operation_id: 'op-tab-0001', conversation_id: 'conv-research-0001', standing_agent_id: 'agent:research:main',
  state: 'running', accepted_at: ago(2) } as ActiveWorkItem];

export const ROSTER: readonly WorkerRosterRow[] = [{ work_origin_id: 'child-origin-0001', state: 'running', title: 'Summarize the logs', standing_agent_id: 'agent:worker:summarizer',
  operation_id: 'op-child-0001', conversation_id: 'conv-child-0001', accepted_at: ago(3), created_at: ago(3) } as unknown as WorkerRosterRow];

const command = (id: string, state: JobRecord['state'], outcome: JobRecord['outcome'] | undefined, args: string[], minutes: number): JobRecord => ({
  job_id: id, job_attempt_id: `${id}-a1`, state, ...(outcome ? { outcome } : {}), control_revision: 2, cancel_requested: false, created_at: ago(minutes), updated_at: ago(minutes - 1),
  command: { command: 'go', args }, producer: { kind: 'work', principal_id: 'principal', host_id: 'host', conversation_id: 'conv-prime-0001', standing_agent_id: 'agent:prime:main', operation_id: 'op-prime', tool_call_id: '' } } as unknown as JobRecord);
export const JOBS: readonly JobRecord[] = [command('job-running-0001', 'running', undefined, ['test', './internal/...'], 5), command('job-done-0002', 'terminal', 'succeeded', ['vet', './...'], 40)];

export const PARKS: PolicyParkPage = { items: [{ park_id: 'park-0001', state: 'parked', reason: 'The request ceiling for this window is reached.', operation_id: 'op-park', attempt_id: 'usage-park', revision: 2,
  standing_agent_id: 'agent:prime:main', conversation_id: 'conv-prime-0001',
  request_policy: { outcome: 'held', occupied_before: 200, config_revision: 7, rule: { enabled: true, request_limit: 200, window_start: ago(60), window_end: ago(-60), scope: { vendor_model_id: 'fixture-model' } } } }],
  has_more: false, total: 1 } as unknown as PolicyParkPage;
