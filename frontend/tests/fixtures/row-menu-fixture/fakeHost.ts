import { useMemo, useState } from 'react';
import type { HostClient } from '../../../src/bridge/client';
import type { DAGHoldRulingCommand, DAGRunStopCommand, DAGSnapshot, DAGTaskCommand } from '../../../src/bridge/generated/dag.gen';
import type { JobTarget } from '../../../src/bridge/generated/jobs.gen';
import type { ControlPlane } from '../../../src/control-plane/useControlPlane';
import type { DAGTaskActions } from '../../../src/control-plane/useDAGTaskActions';
import type { BoardLaneDismissalController } from '../../../src/control-plane/useBoardLaneDismissal';
import type { DAGJobsArtifactsController } from '../../../src/control-plane/useDAGJobsArtifacts';
import { AGENTS, HOLDS, JOBS, OPERATIONS, PARKS, ROSTER, RUNS, runSnapshot } from './fakeData';

export type Log = (who: 'handler' | 'host' | 'app' | 'content-menu', text: string) => void;

const never = () => new Promise<never>(() => undefined);

function snapshotFor(runId: string): DAGSnapshot {
  return { schema_version: 'gormlin.dag.snapshot.v1', configuration_revision: 1, agents: AGENTS, generated_at: new Date().toISOString(), holds: HOLDS, holds_has_more: false,
    revision: 1, runs: RUNS, ...(runSnapshot(runId) ? { run: runSnapshot(runId) } : {}), has_more: false } as DAGSnapshot;
}

/**
 * A host in memory for the Board, Jobs and command-job views: reads return the fixture's state; every command the
 * views send is logged and settled; a read this fixture does not serve stays pending (the view shows it reading).
 */
export function createFakeClient(log: Log): { readonly client: HostClient; readonly unserved: () => readonly string[] } {
  const unserved = new Set<string>();
  const settle = (name: string, text: string, reply: unknown = {}) => { log('host', `${name} ${text}`); return Promise.resolve(reply); };
  const impl: Record<string, unknown> = {
    hostState: () => 'host',
    lastReady: () => null,
    subscribeEvents: () => () => undefined,
    subscribeHostReady: () => () => undefined,
    subscribeErrors: () => () => undefined,
    uiEvent: async () => ({}),
    queryDAG: async (query: { run_id?: string }) => snapshotFor(query.run_id ?? ''),
    jobsList: async () => ({ jobs: JOBS, next_cursor: '' }),
    listOllamaSetupJobs: async () => ({ jobs: [], total_exact: true, next_cursor: '' }),
    readWorkerRoster: async () => ({ available: true, rows: ROSTER, next_cursor: '' }),
    heartbeatList: async () => [],
    readPolicyParks: async () => PARKS,
    jobsStatus: async (target: JobTarget) => { const job = JOBS.find((item) => item.job_id === target.job_id) ?? JOBS[0];
      return { job, output_unavailable: false, actions: [], can_cancel: job.state !== 'terminal', can_resolve_retaining_resources: false }; },
    jobsOutput: async () => ({ parts: [{ source: 'stdout', data_base64: btoa('ok  \tgithub.com/example/fixture\t0.42s\n') }], next_cursor: 40, has_more: false,
      coverage: { retained_bytes: 40, dropped_bytes: 0, drain_complete: true, unobserved_tail: false, loss_reasons: [] }, redacted_bytes: 0 }),
    queryLiveControl: async (operationId: string) => ({ target: { operation_id: operationId, provider: { phase: 'live', can_steer: true }, foreground_waiters: [] } }),
    liveControlHistory: async () => ({ receipts: [] }),
    controlDAG: (command: DAGTaskCommand) => settle('controlDAG', `${command.action} ${command.task_id}`, { disposition: 'cancel_requested' }),
    stopDAGRun: (command: DAGRunStopCommand) => settle('stopDAGRun', command.run_id, { disposition: 'stop_requested' }),
    ruleDAGHold: (command: DAGHoldRulingCommand) => settle('ruleDAGHold', `${command.action} ${command.hold_id}`, { command_id: command.command_id, trace_id: command.trace_id,
      hold_id: command.hold_id, run_id: command.run_id, task_id: command.task_id, attempt_id: '', applied: true, disposition: 'applied' }),
    cancel: (operationId: string) => settle('cancel', operationId, { outcome: 'cancel_requested' }),
    stopChild: (origin: string) => settle('stopChild', origin, { disposition: 'cancel_requested' }),
    jobsCancel: (command: { job_id: string }) => settle('jobsCancel', command.job_id, { action: { receipt: { receipt_id: 'fixture-receipt', action: 'cancel' } } }),
    jobsArchive: (id: string) => settle('jobsArchive', id),
    jobsDelete: (id: string) => settle('jobsDelete', id),
    rulePolicyPark: (command: { action: string; park_id: string; command_id: string }) => settle('rulePolicyPark', `${command.action} ${command.park_id}`, { command_id: command.command_id, applied: true }),
  };
  const client = new Proxy(impl, {
    get(target, name) {
      if (typeof name === 'symbol' || name === 'then') return undefined;
      if (name in target) return target[name];
      return () => { unserved.add(name); return never(); };
    },
  }) as unknown as HostClient;
  return { client, unserved: () => [...unserved].sort() };
}

/** The shell's control plane over the fixture runs: selection is real state; Stop DAG and paging are logged. */
export function useFakePlane(log: Log): ControlPlane {
  const [selectedRunId, setRunId] = useState('run-live-0001');
  const [selectedTaskId, setTaskId] = useState('');
  const snapshot = useMemo(() => snapshotFor(selectedRunId), [selectedRunId]);
  const runPage = { page: { state: 'ready', runs: snapshot.runs, has_more: snapshot.has_more }, pageMatches: true,
    error: null, loading: false, refresh: async () => undefined };
  return { snapshot, runPage, selectedRunId, selectedTaskId, selectedHold: null,
    selectRun: (id: string) => { log('handler', `plane.selectRun(${id})`); setRunId(id); setTaskId(''); },
    selectTask: (id: string) => { log('handler', `plane.selectTask(${id})`); setTaskId(id); },
    selectHold: () => undefined, beforeSequence: undefined, changePage: () => log('handler', 'plane.changePage()'), loading: false, error: null,
    refresh: async () => undefined, stopRun: () => log('handler', `plane.stopRun() for ${selectedRunId} (the Stop DAG button)`), stopPending: false, stopReceipt: null,
    stopError: null, holdView: { includeSettled: false, onChange: () => undefined } } as unknown as ControlPlane;
}

export function fakeTaskActions(log: Log): DAGTaskActions {
  return { pending: false, receipt: null, error: null, scope: null,
    issue: async (command) => { log('handler', `taskActions.issue(${command.action}, ${command.task_id})`); } };
}

export function fakeDismissal(log: Log): BoardLaneDismissalController {
  return { hidden: () => false, dismiss: (agentId) => log('handler', `dismissal.dismiss(${agentId})`), pending: false, restoring: false, dismissing: () => false,
    restore: () => undefined, hiddenCount: 0, restoreButtonRef: { current: null }, notice: null };
}

export function fakeArtifacts(log: Log): DAGJobsArtifactsController {
  return { loading: false, error: '', commands: [], model: undefined, canReviewAll: false, reviewAll: () => undefined, reviewAllUnavailable: 'Run review is not part of this fixture.',
    reviewAllPending: false, reviewAllError: '', onDiff: undefined, onOpen: undefined, onRevert: undefined, reverting: () => false, refresh: () => undefined, retry: () => undefined,
    reviewProposal: (id: string) => log('handler', `onReviewProposal(${id}) (Review this change: opens the Board's review pane)`) } as unknown as DAGJobsArtifactsController;
}

export { OPERATIONS };
