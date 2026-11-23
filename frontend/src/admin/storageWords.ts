import type { StorageSettings } from '../bridge/storageClient';

export type StorageKey = keyof StorageSettings;

export interface StorageFieldSpec {
  readonly key: StorageKey;
  readonly label: string;
  readonly unit: 'hours' | 'days';
  readonly group: 'archive' | 'delete';
  readonly help: string;
}

/** Every threshold, in the words the page shows. The label matches what the host says when it refuses a value. */
export const STORAGE_FIELDS: readonly StorageFieldSpec[] = [
  { key: 'archive_command_jobs_after_hours', label: 'Archive command jobs after', unit: 'hours', group: 'archive', help: 'Each command an agent ran, counted from when it finished.' },
  { key: 'archive_work_jobs_after_days', label: 'Archive child, DAG and goal jobs after', unit: 'days', group: 'archive', help: 'Counted from when the job finished.' },
  { key: 'archive_transcripts_after_days', label: 'Archive conversations after', unit: 'days', group: 'archive', help: 'Counted from the last message. A conversation that is open, running or waiting on work is never archived.' },
  { key: 'delete_archived_command_jobs_after_days', label: 'Delete archived command jobs after', unit: 'days', group: 'delete', help: 'Counted from when the job was archived. One archived before archive times were recorded is never deleted by this; archive it again to start its clock.' },
  { key: 'delete_archived_work_jobs_after_days', label: 'Delete archived child, DAG and goal jobs after', unit: 'days', group: 'delete', help: 'Counted from when the job was archived.' },
  { key: 'delete_archived_transcripts_after_days', label: 'Delete archived conversations after', unit: 'days', group: 'delete', help: 'Counted from when the conversation was archived. One archived before conversations were compressed is never deleted by this.' },
];

export const KIND_WORDS: Readonly<Record<string, string>> = {
  command: 'Command jobs', child: 'Child jobs', dag: 'DAG jobs', goal: 'Goal jobs', dag_command: 'DAG command records',
  transcript: 'Conversations', archived_command: 'Archived command jobs',
};

export const SKIP_WORDS: Readonly<Record<string, string>> = {
  running: 'still running', held: 'on hold', undelivered_result: 'result not yet delivered', open_in_tab: 'open in a tab', live_worker: 'has a live worker',
  queued_message: 'has a queued message', active_goal: 'has an active goal', running_child_or_dag: 'has a running child or DAG', goal_not_finished: 'goal not stopped or completed',
  run_not_terminal: 'run not finished', held_task: 'has a held task', parent_not_terminal: 'its run is not finished', failed_will_retry: 'failed, will retry next pass',
  already_being_changed: 'being changed by something else', interrupted: 'interrupted by a restart, may still be resumed', agent_main: 'is an agent\'s main conversation',
  open_hold: 'has an open question waiting', appended_recently: 'was used again while it was being archived', unverified: 'its queued messages could not be read',
  age_unknown: 'has no finish time', kept_for_replay: 'kept so a repeated command is recognised', archive_age_unknown: 'archived before the archive time was recorded; archive it again to start its clock',
  archived_recently: 'archived again recently', restored: 'was restored meanwhile',
};

export const kindWord = (kind: string): string => KIND_WORDS[kind] ?? kind.replace(/_/g, ' ');
export const skipWord = (reason: string): string => SKIP_WORDS[reason] ?? reason.replace(/_/g, ' ');

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 1024) return `${Math.max(0, Math.round(bytes || 0))} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let value = bytes / 1024; let unit = 0;
  while (value >= 1024 && unit < units.length - 1) { value /= 1024; unit += 1; }
  return `${value >= 100 ? Math.round(value) : value.toFixed(1)} ${units[unit]}`;
}

/** Turns a typed box into a whole number of hours or days; undefined when it is not one. */
export function parseWhole(text: string): number | undefined {
  const trimmed = text.trim();
  return /^\d{1,7}$/.test(trimmed) ? Number(trimmed) : undefined;
}

export const unitWord = (unit: 'hours' | 'days', value: number): string => value === 1 ? unit.slice(0, -1) : unit;
