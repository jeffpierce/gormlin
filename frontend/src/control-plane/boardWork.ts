import type { ConversationCatalogEntry } from '../bridge/generated/conversation.gen';
import type { DAGRunSummary } from '../bridge/generated/dag.gen';
import type { ActiveWorkItem } from '../bridge/generated/globalWork.gen';
import type { HeartbeatOccurrence, HeartbeatSchedule } from '../bridge/generated/heartbeat.gen';
import type { JobRecord } from '../bridge/generated/jobs.gen';
import type { WorkerRosterRow, WorkerRosterStopOutcome } from '../bridge/workerRosterClient';
import type { OllamaSetupJob } from '../bridge/onboardingLocalClient';
import { setupJobNeedsReview } from '../onboarding/ollamaSetupFacts';
import { setupAcknowledgmentBlocked } from './boardSetupStatus';
import { stateFor, type PresentationState } from '../state-vocab';
import type { BoardGoal } from './boardGoals';

/** What a Board row is, shown as a small label under the name. */
export type BoardKind = 'main' | 'tab' | 'child' | 'dag-worker' | 'dag-run' | 'command' | 'heartbeat' | 'goal' | 'embedding-setup';
export const KIND_LABEL: Record<BoardKind, string> = { main: 'Main', tab: 'Tab', child: 'Child agent', 'dag-worker': 'Job worker', 'dag-run': 'Job run', command: 'Command job', heartbeat: 'Heartbeat', goal: 'Goal', 'embedding-setup': 'Ollama setup' };

/** How a row is stopped: the existing request for its kind, or the stated reason there is none. */
export type BoardStop = { readonly kind: 'conversation'; readonly operationId: string }
  | { readonly kind: 'child'; readonly row: WorkerRosterRow }
  | { readonly kind: 'dag-run'; readonly run: DAGRunSummary }
  | { readonly kind: 'command'; readonly job: JobRecord }
  | { readonly kind: 'goal'; readonly goal: BoardGoal }
  | { readonly kind: 'embedding-setup'; readonly job: OllamaSetupJob }
  | { readonly kind: 'none'; readonly reason: string };

export interface BoardRow {
  readonly key: string;
  readonly live: boolean;
  readonly kind: BoardKind;
  readonly name: string;
  readonly state: PresentationState;
  readonly note?: string;
  readonly task: string;
  readonly progress?: { readonly done: number; readonly total: number };
  readonly startedAt?: string;
  readonly endedAt?: string;
  readonly conversationId?: string;
  readonly noTabReason: string;
  readonly runId?: string;
  /** The job file this row is backed by; absent for rows with none (conversations, heartbeats, DAG workers). */
  readonly jobId?: string;
  /** Set on goal rows: the goal's steps, Jobs and identity. */
  readonly goal?: BoardGoal;
  readonly setupJob?: OllamaSetupJob;
  readonly stop: BoardStop;
  /** A command an agent ran as a tool step: its outcome went back to that agent, which may fix and rerun it,
   * so it is not a Board failure of its own (project lead, 2026-11-04: failures for commands that get redone are not a good look). */
  readonly agentStep?: boolean;
}

export function setupJobRow(job: OllamaSetupJob): BoardRow {
  const live = job.job_state === 'running' || job.job_state === 'held';
  const status = String(job.operation.status);
  const shown = job.job_state === 'interrupted' ? opState('interrupted') : status === 'succeeded' ? opState('completed') : opState(status);
  const needsReview = setupJobNeedsReview(job);
  const completedPhase = job.job_state === 'interrupted' && job.effect_state === 'completed' && Boolean(job.effect_phase);
  const phaseDetail = completedPhase ? `${setupAcknowledgmentBlocked(job) ? 'Earlier observation: ' : 'Saved '}${job.effect_phase} phase returned successfully; overall setup result is unknown.` : '';
  const details = [job.operation.stage || job.setup_action, job.operation.cause, phaseDetail || (needsReview ? 'Outcome unconfirmed; review before acknowledging.' : ''), job.cleanup_unconfirmed ? 'Cleanup is unconfirmed.' : ''].filter(Boolean).join(' · ');
  return { key: `setup:${job.job_id}`, live, kind: 'embedding-setup', jobId: job.job_id, setupJob: job,
    name: `Ollama ${job.operation.model}`, ...shown, task: details, startedAt: job.created_at, endedAt: live ? undefined : job.updated_at,
    noTabReason: 'Setup is not attached to a conversation.',
    ...(job.operation.total > 0 ? { progress: { done: job.operation.completed, total: job.operation.total } } : {}),
    stop: live && !job.cancel_requested ? { kind: 'embedding-setup', job } : { kind: 'none', reason: live ? 'Stop already requested.' : 'This setup is not running.' } };
}

/** A presentation state plus the plain-language qualifier shown beside its word (the closed vocabulary has no `stopping` or `queued`). */
export interface Shown { readonly state: PresentationState; readonly note?: string }
const word = (state: PresentationState, note: string): Shown => ({ state, note });
const plain = (state: PresentationState): Shown => ({ state });
const ACTIVE_OP = ['admitted', 'queued', 'running', 'operator_wait', 'cancelling'];

export function opState(state: string): Shown {
  switch (state) {
    case 'running': return plain(stateFor('running'));
    case 'queued': case 'admitted': return word(stateFor('pending'), state === 'admitted' ? 'starting' : 'queued');
    case 'operator_wait': return word(stateFor('holding'), 'waiting for you');
    case 'cancelling': return word(stateFor('cancelled'), 'stopping');
    case 'completed': return plain(stateFor('completed'));
    case 'failed': case 'delivery_failed': return plain(stateFor('failed'));
    case 'cancelled': case 'stopped': return plain(stateFor('cancelled'));
    case 'held': return plain(stateFor('holding'));
    case 'interrupted': return plain(stateFor('interrupted'));
    case 'unavailable': return plain(stateFor('unavailable'));
    default: return word(stateFor('unavailable'), state);
  }
}

export function conversationRows(ops: readonly ActiveWorkItem[], catalog: readonly ConversationCatalogEntry[], claimed: ReadonlySet<string>): BoardRow[] {
  return ops.filter((op) => !claimed.has(op.operation_id)).map((op) => {
    const entry = catalog.find((item) => item.conversation_id === op.conversation_id);
    const main = entry?.is_current_main === true;
    const wait = op.provider_wait ? (op.provider_wait.reason === 'provider_cooldown' ? 'waiting on provider cooldown' : 'waiting on account pace') : 'turn in progress';
    return { key: `op:${op.operation_id}`, live: true, kind: main ? 'main' : 'tab', name: main ? 'Main' : entry?.title || op.standing_agent_id,
      ...opState(op.state), task: wait, startedAt: op.accepted_at, conversationId: op.conversation_id, noTabReason: '',
      stop: op.state === 'cancelling' ? { kind: 'none', reason: 'Stop already requested.' } : { kind: 'conversation', operationId: op.operation_id } };
  });
}

/** A child that has a finish time has ended: it is never active and has nothing to stop. */
export const canStopChild = (row: WorkerRosterRow) => !row.finished_at && (row.state === 'admitted' || Boolean(row.operation_id && ['unavailable', 'queued', 'running', 'operator_wait', 'cancelling'].includes(row.state)));

/** What a settled child Stop means for the person; empty when the refreshed row says it all. */
export function childStopNotice(reply: WorkerRosterStopOutcome): string {
  if (reply.disposition === 'already_finished') return 'This agent had already finished.';
  if (reply.disposition === 'cancel_requested' && reply.cancel_outcome === 'not_found') return 'That operation is no longer active; refreshed state will show its retained outcome.';
  return '';
}

export function rosterRow(row: WorkerRosterRow): BoardRow {
  const dag = row.upstream !== undefined;
  const stoppable = canStopChild(row) && row.state !== 'cancelling';
  return { key: `child:${row.work_origin_id}`, live: isActiveRoster(row), kind: dag ? 'dag-worker' : 'child', ...(dag ? {} : { jobId: row.work_origin_id }), name: row.title || row.standing_agent_id,
    ...opState(row.state), task: row.error?.message || row.title || row.standing_agent_id, startedAt: row.accepted_at ?? row.created_at, endedAt: row.finished_at,
    conversationId: row.current_target?.conversation_id ?? row.conversation_id, noTabReason: '',
    ...(row.upstream ? { runId: row.upstream.run_id } : {}),
    stop: stoppable ? { kind: 'child', row } : { kind: 'none', reason: row.state === 'cancelling' ? 'Stop already requested.' : 'This worker is not running.' } };
}

export const isActiveRoster = (row: WorkerRosterRow) => !row.finished_at && ACTIVE_OP.includes(row.state);

export function dagRunRow(run: DAGRunSummary): BoardRow {
  const live = ['running', 'held', 'pending', 'ready'].includes(run.state);
  const p = run.progress;
  const base: Shown = run.state === 'held' ? plain(stateFor('holding')) : run.state === 'ready' || run.state === 'pending' ? plain(stateFor('pending')) : opState(run.state);
  return { key: `run:${run.run_id}`, live, kind: 'dag-run', name: run.title || run.run_id, runId: run.run_id, jobId: run.run_id,
    ...(run.stop_requested && live ? word(stateFor('cancelled'), 'stopping') : base),
    task: p ? `${p.completed}/${p.total} tasks done${p.active ? `, ${p.active} active` : ''}${p.held ? `, ${p.held} held` : ''}` : 'Open the run for its tasks',
    ...(p && p.total > 0 ? { progress: { done: p.completed, total: p.total } } : {}), startedAt: run.created_at, endedAt: live ? undefined : run.ended_at,
    conversationId: run.parent.conversation_id, noTabReason: '',
    stop: live && run.stop_requested !== true ? { kind: 'dag-run', run } : { kind: 'none', reason: live ? 'Stop already requested.' : 'This run has finished.' } };
}

const commandText = (job: JobRecord) => [job.command?.command || job.command?.executable || 'command', ...(job.command?.args ?? [])].join(' ');

export function jobRow(job: JobRecord): BoardRow {
  const live = job.state !== 'terminal';
  const shown: Shown = live ? (job.state === 'running' ? plain(stateFor('running')) : word(stateFor('pending'), job.state === 'starting' ? 'starting' : 'accepted'))
    : job.outcome === 'succeeded' ? plain(stateFor('completed')) : job.outcome === 'failed' ? plain(stateFor('failed')) : job.outcome === 'cancelled' ? plain(stateFor('cancelled')) : job.outcome === 'interrupted' ? plain(stateFor('interrupted')) : word(stateFor('unavailable'), job.outcome ?? 'no outcome');
  const producerConversation = job.producer?.conversation_id;
  const conversationId = typeof producerConversation === 'string' && producerConversation !== '' ? producerConversation : undefined;
  return { key: `job:${job.job_id}/${job.job_attempt_id}`, live, kind: 'command', jobId: job.job_id, name: (job.command?.command || job.command?.executable || 'command').split(/[\\/]/).pop() || 'command',
    ...(job.cancel_requested && live ? word(stateFor('cancelled'), 'stopping') : shown), task: commandText(job), startedAt: job.created_at, endedAt: live ? undefined : job.updated_at,
    conversationId, noTabReason: 'The host did not report which conversation started this job.',
    agentStep: Boolean(job.producer?.tool_call_id),
    stop: live && !job.cancel_requested ? { kind: 'command', job } : { kind: 'none', reason: live ? 'Stop already requested.' : 'This job has finished.' } };
}

/** The Board's "Failed recently" count: failed rows the operator would act on. An agent's own tool-step
 * command is left out (its row still shows the real outcome in Recent jobs). */
export function failedRecentlyCount(recent: readonly BoardRow[]): number {
  return recent.filter((row) => row.state === stateFor('failed') && row.agentStep !== true).length;
}

export function heartbeatRow(schedule: HeartbeatSchedule, occurrence: HeartbeatOccurrence): BoardRow | undefined {
  const execution = occurrence.execution;
  if (!execution) return undefined;
  const live = ACTIVE_OP.includes(execution.state);
  const interval = schedule.interval_seconds;
  const intervalText = interval === undefined ? 'interval not observed' : formatHeartbeatInterval(interval);
  return { key: `hb:${occurrence.occurrence_id}`, live, kind: 'heartbeat', name: `Heartbeat ${schedule.standing_agent_id.split(':')[1] || schedule.standing_agent_id}`,
    ...opState(execution.state), task: execution.reason || (schedule.cron ? `cron ${schedule.cron}` : `every ${intervalText}`), startedAt: occurrence.due_at,
    endedAt: live ? undefined : execution.observed_at, conversationId: schedule.destination.conversation_id, noTabReason: '',
    stop: live && execution.operation_id && execution.state !== 'cancelling' ? { kind: 'conversation', operationId: execution.operation_id } : { kind: 'none', reason: 'This heartbeat run is not stoppable now.' } };
}

function formatHeartbeatInterval(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const remainder = seconds % 60;
  if (minutes === 0) return `${seconds} sec`;
  return remainder === 0 ? `${minutes} min` : `${minutes} min ${remainder} sec`;
}

export const splitRows = (rows: readonly BoardRow[]) => ({ active: rows.filter((row) => row.live), recent: rows.filter((row) => !row.live)
  .sort((a, b) => Date.parse(b.endedAt ?? b.startedAt ?? '') - Date.parse(a.endedAt ?? a.startedAt ?? '')).slice(0, 20) });

export function elapsedText(from: string | undefined, to: string | undefined, now: number): string {
  const start = Date.parse(from ?? '');
  if (!Number.isFinite(start)) return 'not started';
  const end = to ? Date.parse(to) : now;
  const seconds = Math.max(0, Math.floor(((Number.isFinite(end) ? end : now) - start) / 1000));
  if (seconds >= 3600) return `${Math.floor(seconds / 3600)}h ${String(Math.floor((seconds % 3600) / 60)).padStart(2, '0')}m`;
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}
