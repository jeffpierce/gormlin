import { stateFor, type PresentationState } from '../state-vocab';
import type { DAGAgentSummary, DAGRunSummary } from '../bridge/generated/dag.gen';

/**
 * Shared, pure helpers for the Jobs surface (run list, tally, task table).
 * No JSX here on purpose — this is state/formatting logic reused by several
 * DAGJobs*.tsx leaves so none of them has to restate it.
 */

export type RunFilter = 'all' | 'active' | 'holds' | 'failed';

/** Verbatim filter labels — the redesign package fixes "Running", not "Active". */
export const FILTER_LABELS: Readonly<Record<RunFilter, string>> = { all: 'All', active: 'Running', holds: 'Holds', failed: 'Failed' };

const terminalTask = new Set(['completed', 'failed', 'cancelled']);
export const runTerminal = new Set(['complete', 'completed', 'failed', 'canceled', 'cancelled']);

/** 'gated' is not a host state: it is how a pending task is drawn when the host names the held task it waits behind. */
export const indicator = (state: string): PresentationState => {
  if (state === 'held') return stateFor('holding');
  if (state === 'interrupted') return stateFor('interrupted');
  if (state === 'ready') return stateFor('pending');
  if (state === 'gated') return stateFor('gated');
  if (state === 'pending' || state === 'running' || state === 'completed' || state === 'failed' || state === 'cancelled') return stateFor(state);
  return stateFor('unavailable');
};

/** Run state words. The host's run states are pending, running, held, completed, failed, cancelled and interrupted; it has no planning or approval phase for a run. */
export const runStateLabel = (state: string): string => {
  const label = ({ pending: 'Pending', held: 'Held', interrupted: 'Interrupted', running: 'Running', complete: 'Complete', completed: 'Complete', failed: 'Failed', canceled: 'Canceled', cancelled: 'Canceled' } as Record<string, string>)[state];
  return label ?? (state || 'No state');
};

/** The state a task is drawn as: its host state, or gated when the host names a held task it waits behind. */
export const taskShownState = (task: { readonly state: string; readonly gated_by?: string }): string =>
  task.state === 'pending' && task.gated_by ? 'gated' : task.state;

/** The leading characters of a run, task or conversation id, as the Jobs surface shows an id. */
export const shortId = (value: string): string => value.slice(0, 13);

/** Task state words as the Jobs table shows them. */
export const taskStateLabel = (state: string): string => ({ pending: 'Pending', ready: 'Pending', gated: 'Gated', running: 'Running', held: 'Holding', completed: 'Completed', failed: 'Failed', cancelled: 'Cancelled', interrupted: 'Interrupted' } as Record<string, string>)[state] ?? state;

/** The tone a run or task state is drawn in: its indicator token for borders and bars, its text token for words. */
export type StateTone = 'running' | 'completed' | 'holding' | 'gated' | 'failed' | 'neutral';
export const stateTone = (state: string): StateTone => {
  if (state === 'running') return 'running';
  if (state === 'complete' || state === 'completed') return 'completed';
  if (state === 'failed') return 'failed';
  if (state === 'gated') return 'gated';
  if (state === 'held' || state === 'holding' || state === 'interrupted') return 'holding';
  return 'neutral';
};

export const count = (value: number | undefined): string => (value === undefined ? 'not read' : String(value));

export const dateText = (value: string): string => { const date = new Date(value); return Number.isFinite(date.valueOf()) ? date.toLocaleString() : 'date not observed'; };

export const ageText = (value: string, now: number = Date.now()): string => {
  const date = new Date(value);
  if (!Number.isFinite(date.valueOf())) return 'time not observed';
  const minutes = Math.max(0, Math.floor((now - date.getTime()) / 60_000));
  if (minutes < 1) return 'now';
  if (minutes < 60) return `${minutes}m`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h`;
  return `${Math.floor(hours / 24)}d`;
};

/** True while a task's elapsed time still runs to `now`. */
export const elapsedRunning = (state: string): boolean => !terminalTask.has(state);

/** A finished task's elapsed time runs to `ended` (when the host observed its result); without one it is unknown. */
export const elapsedText = (value: string | undefined, state: string, ended: string | undefined, now: number): string => {
  if (!value) return '—';
  if (terminalTask.has(state) && !ended) return '—';
  const start = new Date(value);
  const end = terminalTask.has(state) && ended ? new Date(ended).getTime() : now;
  if (!Number.isFinite(start.valueOf()) || !Number.isFinite(end)) return '—';
  const seconds = Math.max(0, Math.floor((end - start.getTime()) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
};

/** "turn 2 of 5", or "turn 2" for a task without a turn limit; empty before the attempt's first turn. */
export const turnText = (attempt: { readonly turn?: number; readonly max_turns?: number } | undefined): string =>
  attempt?.turn ? `turn ${attempt.turn}${attempt.max_turns ? ` of ${attempt.max_turns}` : ''}` : '';

/** An agent's display name from the run's agent summaries; the standing agent id only when no name was observed. */
export const agentName = (agents: readonly DAGAgentSummary[], id: string): string =>
  agents.find((agent) => agent.standing_agent_id === id)?.display_name || id;

/** A hold that still needs (or is mid-) a ruling — matches DAGHolds.tsx's own isActiveHold. */
export const isActiveHold = (state: string): boolean => state === 'open' || state === 'ruled' || state === 'cancel_requested';

/** An interrupted run ended unfinished: it is listed with the runs that are over, though Stop can still close it. */
export const active = (run: DAGRunSummary): boolean => !(runTerminal.has(run.state) || run.state === 'interrupted') || (run.progress?.active ?? 0) > 0;

/** Running filter means an observed running run or at least one observed active task. */
export const running = (run: DAGRunSummary): boolean => run.state === 'running' || (run.progress?.active ?? 0) > 0;

export const summaryMatches = (run: DAGRunSummary, filter: RunFilter): boolean =>
  filter === 'all' ? true : filter === 'active' ? running(run) : filter === 'holds' ? run.state === 'held' || (run.progress?.held ?? 0) > 0 : run.state === 'failed' || (run.progress?.failed ?? 0) > 0;

const isToday = (value: string): boolean => { const date = new Date(value); const now = new Date(); return Number.isFinite(date.valueOf()) && date.toDateString() === now.toDateString(); };

export function runGroups(runs: readonly DAGRunSummary[]) {
  return [
    { label: 'Active', rows: runs.filter(active) },
    { label: 'Today', rows: runs.filter((run) => !active(run) && isToday(run.created_at)) },
    { label: 'Earlier', rows: runs.filter((run) => !active(run) && !isToday(run.created_at)) },
  ].filter((group) => group.rows.length > 0);
}

/** Loaded-pages-only search: matches what the existing jobs read has already returned. */
export const runSearchMatches = (run: DAGRunSummary, search: string): boolean => {
  const text = search.trim().toLowerCase();
  if (!text) return true;
  return run.title.toLowerCase().includes(text) || run.run_id.toLowerCase().includes(text);
};

export const taskSearchMatches = (title: string, key: string, taskId: string, search: string): boolean => {
  const text = search.trim().toLowerCase();
  if (!text) return true;
  return title.toLowerCase().includes(text) || key.toLowerCase().includes(text) || taskId.toLowerCase().includes(text);
};
