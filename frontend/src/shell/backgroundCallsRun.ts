import type { HostClient } from '../bridge/client';
import { typedErrorOf } from './transcriptModel';
import { backgroundOutcomeOf, type BackgroundCall, type BackgroundPhase, type BackgroundSurface, type BackgroundTrigger } from './backgroundCallsModel';

export type BackgroundCallsClient = Pick<HostClient, 'queryLiveControl' | 'controlLive' | 'jobsStatus' | 'uiEvent' | 'subscribeEvents'>;

export interface MoveDeps {
  readonly client: BackgroundCallsClient;
  readonly mark: (toolCallId: string, phase: BackgroundPhase) => void;
}

export interface MoveRequest { readonly trigger: BackgroundTrigger; readonly surface: BackgroundSurface }

/**
 * Sends one Detach per waiting command, one at a time. Each command re-reads
 * its operation's current target first, because the host compares the exact
 * target it returned and every control advances that target. A command whose
 * waiter is no longer listed is left alone; nothing is retried automatically.
 * Returns each command's plain outcome, in order.
 */
export async function moveToBackground({ client, mark }: MoveDeps, calls: readonly BackgroundCall[], request: MoveRequest): Promise<string[]> {
  const outcomes: string[] = [];
  for (const call of calls) {
    const sentAt = Date.now();
    mark(call.toolCallId, 'sending');
    let phase: BackgroundPhase = 'refused'; let outcome = 'not_waiting'; let reason = '';
    try {
      const query = await client.queryLiveControl(call.operationId);
      const waiter = query.target?.foreground_waiters?.find((candidate) => candidate.waiter_id === call.waiter.waiter_id);
      reason = query.error?.code ?? '';
      if (query.target !== undefined && waiter !== undefined) {
        let commandId: string;
        try { commandId = crypto.randomUUID(); } catch { commandId = ''; }
        if (commandId === '') { phase = 'refused'; outcome = 'unreachable'; reason = 'command_identity_unavailable'; } else {
          try {
            const settled = backgroundOutcomeOf(await client.controlLive({ command_id: commandId, target: query.target, action: 'detach', waiter }));
            phase = settled.phase; outcome = settled.outcome; reason = settled.reason;
          } catch (error) {
            // Sent, but no settled reply: the move may or may not have happened.
            phase = 'uncertain'; outcome = 'unconfirmed'; reason = typedErrorOf(error)?.code ?? 'reply_unavailable';
          }
        }
      }
    } catch (error) {
      // The check failed before any command was sent: nothing was moved.
      phase = 'refused'; outcome = 'unreachable'; reason = typedErrorOf(error)?.code ?? 'query_unavailable';
    }
    mark(call.toolCallId, phase);
    outcomes.push(outcome);
    void client.uiEvent({ level: phase === 'uncertain' ? 'warn' : 'info', event: 'chat.background.outcome', surface: request.surface,
      operation_id: call.operationId, conversation_id: call.conversationId,
      fields: { trigger: request.trigger, tool_call_id: call.toolCallId, job_id: call.waiter.job_id, outcome, reason,
        request_ms: Date.now() - sentAt, ...elapsedSince(call.startedAt) } }).catch(() => undefined);
  }
  return outcomes;
}

/** How long the command had been running, when its job's start is known. */
export function elapsedSince(startedAt: string | undefined): { command_elapsed_ms?: number } {
  const started = startedAt === undefined ? Number.NaN : Date.parse(startedAt);
  return Number.isFinite(started) ? { command_elapsed_ms: Math.max(0, Date.now() - started) } : {};
}
