import type { StorageSettings } from '../bridge/storageClient';

/** The numeric thresholds; the one yes/no setting (keep_superseded_run_transcripts) has its own checkbox. */
export type StorageKey = Exclude<keyof StorageSettings, 'keep_superseded_run_transcripts'>;

export interface StorageFieldSpec {
  readonly key: StorageKey;
  readonly label: string;
  readonly unit: 'hours' | 'days';
  readonly help: string;
  /** Which card shows it: archiving moves things out of the way, deleting removes archived things for good. */
  readonly group: 'archive' | 'delete';
}

/**
 * The thresholds the cleanup pass acts on, in the words the page shows; every one of them does something. The label
 * matches what the host says when it refuses a value. 0 means never for all of them.
 */
export const STORAGE_FIELDS: readonly StorageFieldSpec[] = [
  { key: 'archive_work_jobs_after_days', label: 'Archive child, DAG and goal jobs after', unit: 'days', group: 'archive', help: 'Finished child agents, DAG runs and goals, counted from their last change. They stay listed and readable once archived. Left alone: anything a goal that is still going uses, a DAG run that has not finished, and a child whose result has not reached its parent yet.' },
  { key: 'archive_transcripts_after_days', label: 'Archive conversations after', unit: 'days', group: 'archive', help: 'A conversation nobody has written to for this long is compressed into the archive; you can restore it from the archive list. Never touched: one open in a tab, an agent\'s main conversation, or one with a reply running, a message waiting, or an unfinished goal, run, worker or question.' },
  { key: 'delete_command_jobs_after_hours', label: 'Delete finished commands after', unit: 'hours', group: 'delete', help: 'Each command an agent ran, in the foreground or in the background, counted from when it finished. Its result is already in the conversation, so the job and its output log are deleted, not archived. Kept: a command still running, one whose result has not reached its conversation yet, and one whose processes may still be running.' },
  { key: 'delete_archived_work_jobs_after_days', label: 'Delete archived child, DAG and goal jobs after', unit: 'days', group: 'delete', help: 'Counted from the day it was archived. A job a goal still lists, or whose result is still owed, is kept.' },
  { key: 'delete_finished_worktrees_after_hours', label: 'Delete finished DAG worktrees after', unit: 'hours', group: 'delete', help: 'The work folders of a DAG run that completed, failed or was stopped, counted from when it ended. The branches stay, so every commit stays reachable. Kept: a folder with uncommitted or untracked work, and every folder of a run that is still running, held or still stopping.' },
  { key: 'worktree_cleanup_every_hours', label: 'Check for finished DAG worktrees every', unit: 'hours', group: 'delete', help: 'The worktree check runs at startup and then this often. 0 means only at startup.' },
  { key: 'delete_archived_transcripts_after_days', label: 'Delete archived conversations after', unit: 'days', group: 'delete', help: 'Counted from the day it was archived. A conversation archived before archive times were recorded is kept; so is one a running child still reads.' },
];

export const KIND_WORDS: Readonly<Record<string, string>> = {
  command: 'Command jobs', child: 'Child jobs', dag: 'DAG jobs', goal: 'Goal jobs', dag_command: 'DAG command records',
  transcript: 'Conversations', run_evidence: 'Run evidence copies',
};

export const SKIP_WORDS: Readonly<Record<string, string>> = {
  running: 'still running', held: 'on hold', resources_retained: 'its processes may still be running', undelivered_result: 'result not yet delivered', open_in_tab: 'open in a tab', live_worker: 'has a live worker',
  queued_message: 'has a queued message', active_goal: 'has an active goal', running_child_or_dag: 'has a running child or DAG', goal_not_finished: 'goal not stopped or completed',
  run_not_terminal: 'run not finished', held_task: 'has a held task', parent_not_terminal: 'its run is not finished', failed_will_retry: 'failed, will retry next pass',
  already_being_changed: 'being changed by something else', interrupted: 'interrupted by a restart, may still be resumed', agent_main: 'is an agent\'s main conversation',
  open_hold: 'has an open question waiting', appended_recently: 'was used again while it was being archived', unverified: 'its queued messages could not be read',
  age_unknown: 'has no finish time', kept_for_replay: 'kept so a repeated command is recognised', archive_age_unknown: 'archived before the archive time was recorded; archive it again to start its clock',
  archived_recently: 'archived again recently', restored: 'was restored meanwhile',
  too_young: 'not old enough yet', detached_result: 'its result is still on its way to a conversation', recently_restored: 'restored recently', queued_inbox: 'has a message waiting',
  catalog_action_busy: 'another conversation action was running, tried again next pass', archive_changed: 'its archive changed while it was checked', placement_changed: 'changed while it was checked',
  auto_archive_off: 'archiving is switched off', invalid_body: 'its record could not be read', restore_stamp_unreadable: 'its restore time could not be read', unreadable: 'could not be read',
  holds_unreadable: 'what still uses it could not be read', wrong_kind: 'not this kind of job',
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
