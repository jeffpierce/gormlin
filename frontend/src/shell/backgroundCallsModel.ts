// What "Run in background" can act on, and the words for what happened. No React
// and no bridge client: the hook (useBackgroundCalls) and the fixture share it.
import type { JobWaiterTarget, LiveControlReply } from '../bridge/generated/liveControl.gen';
import { chordAria, chordText } from '../browser/browserChord';
import type { TranscriptSegment } from './Transcript';
import type { ShellMessage, ShellToolCall } from './transcriptModel';

/**
 * Tool calls whose running work the host can hand to the background: a
 * foreground exec runs as a command job the turn waits on, and only that wait
 * can be transferred (the job keeps running; its result is delivered later).
 * Other long calls (ask_user, a hold, an MCP or browser call, computer use, a
 * native agent's own tools) have no transferable owner, so nothing is offered.
 */
export const FOREGROUND_JOB_TOOLS: ReadonlySet<string> = new Set(['exec']);

export interface RunningCall { readonly conversationId: string; readonly operationId: string; readonly toolCallId: string }

export type BackgroundPhase = 'ready' | 'sending' | 'moved' | 'refused' | 'uncertain';
export type BackgroundSurface = 'chat' | 'board';
export type BackgroundTrigger = 'composer' | 'row' | 'keyboard';

/** One running command the turn waits on, matched to its transcript row by tool call id. */
export interface BackgroundCall extends RunningCall {
  readonly waiter: JobWaiterTarget;
  readonly startedAt?: string;
  readonly phase: BackgroundPhase;
}

function walk(conversationId: string, operationId: string | undefined, segments: readonly TranscriptSegment<ShellToolCall>[], out: RunningCall[]): void {
  for (const segment of segments) {
    if (segment.kind === 'input-item') { walk(conversationId, operationId, segment.segments, out); continue; }
    if (segment.kind !== 'tool-call' || segment.toolCall.kind !== 'live-tool-call' || operationId === undefined) continue;
    const call = segment.toolCall;
    if (call.status === 'running' && FOREGROUND_JOB_TOOLS.has(call.name) && call.toolCallId) out.push({ conversationId, operationId, toolCallId: call.toolCallId });
  }
}

/** The foreground command rows still running in one conversation's transcript. */
export function runningForegroundCalls(conversationId: string, messages: readonly ShellMessage[]): RunningCall[] {
  const out: RunningCall[] = [];
  for (const message of messages) walk(conversationId, message.chronology?.operationId, message.segments, out);
  return out;
}

/** The job a finished exec row was moved to, read from its own result (waiter_state transferred). */
export function movedJobOf(raw: string | undefined): { readonly jobId: string } | null {
  if (!raw || !raw.includes('transferred')) return null;
  try {
    const value: unknown = JSON.parse(raw);
    if (typeof value !== 'object' || value === null) return null;
    const row = value as Record<string, unknown>;
    return row.waiter_state === 'transferred' && typeof row.job_id === 'string' ? { jobId: row.job_id } : null;
  } catch { return null; }
}

export interface BackgroundOutcome { readonly phase: BackgroundPhase; readonly outcome: string; readonly reason: string }

/** The host's settled command, read as one plain outcome. Never a code. */
export function backgroundOutcomeOf(reply: LiveControlReply): BackgroundOutcome {
  const command = reply.command;
  const reason = command?.result?.reason ?? reply.error?.code ?? '';
  if (command?.state === 'detached') return { phase: 'moved', outcome: 'moved', reason };
  if (reply.error !== undefined || command === undefined || command.state === 'interrupted') return { phase: 'uncertain', outcome: 'unconfirmed', reason };
  if (reason.startsWith('job_completed_before_detach')) return { phase: 'refused', outcome: 'already_finished', reason };
  // A second move finds the command already in the background: for the person that is the move having happened.
  if (reason === 'moved_before_detach') return { phase: 'moved', outcome: 'moved', reason };
  if (reason === 'execution_deadline_before_detach') return { phase: 'refused', outcome: 'time_limit_first', reason };
  if (reason === 'cancel_before_detach' || reason === 'shutdown_before_detach') return { phase: 'refused', outcome: 'already_stopping', reason };
  if (command.state === 'refused_no_effect') return { phase: 'refused', outcome: 'changed', reason };
  return { phase: 'uncertain', outcome: 'unconfirmed', reason };
}

/** The one sentence the person reads for a press, by what happened to each command. */
export function backgroundSentence(outcomes: readonly string[]): string {
  const moved = outcomes.filter((outcome) => outcome === 'moved').length;
  if (outcomes.includes('unconfirmed')) return 'Gormlin could not confirm that the command moved to the background. Check it in Jobs.';
  if (moved > 0) {
    const what = moved === 1 ? 'the command' : `${moved} commands`;
    const left = outcomes.length - moved;
    const rest = left === 0 ? '' : left === 1 ? ' One other command was not moved: it had finished, stopped or changed.'
      : ` ${left} other commands were not moved: they had finished, stopped or changed.`;
    return `Moved ${what} to the background. The agent carries on, and the result appears in this chat when it finishes. You can also find it in Jobs.${rest}`;
  }
  if (outcomes.includes('already_finished')) return 'The command had already finished, so there was nothing to move.';
  if (outcomes.includes('time_limit_first')) return 'The command reached its time limit just before the move, so it was stopped instead.';
  if (outcomes.includes('already_stopping')) return 'The command was already being stopped, so it was not moved.';
  if (outcomes.includes('not_waiting')) return 'The command was no longer waiting, so nothing was moved.';
  if (outcomes.includes('unreachable')) return 'Gormlin could not check the command, so nothing was moved. Try again.';
  return 'The command changed before it could be moved, so nothing was moved. Try again.';
}

/** Ctrl+B on Windows and Linux, Cmd+B on macOS, as text and as aria-keyshortcuts. */
export const backgroundShortcut = { text: chordText('B'), aria: chordAria('B') } as const;
