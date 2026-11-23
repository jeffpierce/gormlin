import type { HostClient } from '../bridge/client';
import { typedErrorOf } from './transcriptModel';
import { backgroundOutcomeOf, type BackgroundCall, type BackgroundPhase, type BackgroundSurface, type BackgroundTrigger } from './backgroundCallsModel';

// queryLiveControl is for finding what can be moved (the button), never for the move itself.
export type BackgroundCallsClient = Pick<HostClient, 'queryLiveControl' | 'controlLive' | 'jobsStatus' | 'uiEvent' | 'subscribeEvents'>;

export interface MoveDeps {
  readonly client: BackgroundCallsClient;
  readonly mark: (toolCallId: string, phase: BackgroundPhase) => void;
}

export interface MoveRequest { readonly trigger: BackgroundTrigger; readonly surface: BackgroundSurface }

/**
 * Sends one Detach per waiting command, all at once, each naming only its
 * operation and waiting command. The host looks the waiter up and decides
 * against the job's real state when the request arrives, so there is nothing to
 * read first and nothing to compare: a command that already moved, finished or
 * is being stopped comes back as a plain answer, not an error. Returns each
 * command's plain outcome, in order.
 */
export async function moveToBackground({ client, mark }: MoveDeps, calls: readonly BackgroundCall[], request: MoveRequest): Promise<string[]> {
  return Promise.all(calls.map((call) => moveOne({ client, mark }, call, request)));
}

async function moveOne({ client, mark }: MoveDeps, call: BackgroundCall, request: MoveRequest): Promise<string> {
  const sentAt = Date.now();
  mark(call.toolCallId, 'sending');
  let phase: BackgroundPhase = 'uncertain'; let outcome = 'unconfirmed'; let reason = ''; let disposition = '';
  let commandId = '';
  try { commandId = crypto.randomUUID(); } catch { commandId = ''; }
  if (commandId === '') {
    // Nothing was sent: no identity could be made.
    phase = 'refused'; outcome = 'not_waiting'; reason = 'command_identity_unavailable';
  } else {
    try {
      const settled = backgroundOutcomeOf(await client.controlLive({ command_id: commandId, operation_id: call.operationId, action: 'detach',
        waiter_id: call.waiter.waiter_id, job_id: call.waiter.job_id }));
      phase = settled.phase; outcome = settled.outcome; reason = settled.reason; disposition = settled.disposition;
    } catch (error) {
      // Sent, but no settled reply: the move may or may not have happened.
      phase = 'uncertain'; outcome = 'unconfirmed'; reason = typedErrorOf(error)?.code ?? 'reply_unavailable';
    }
  }
  mark(call.toolCallId, phase);
  void client.uiEvent({ level: phase === 'uncertain' ? 'warn' : 'info', event: 'chat.background.outcome', surface: request.surface,
    operation_id: call.operationId, conversation_id: call.conversationId,
    fields: { trigger: request.trigger, tool_call_id: call.toolCallId, job_id: call.waiter.job_id, outcome, reason, disposition,
      request_ms: Date.now() - sentAt, ...elapsedSince(call.startedAt) } }).catch(() => undefined);
  return outcome;
}

/** How long the command had been running, when its job's start is known. */
export function elapsedSince(startedAt: string | undefined): { command_elapsed_ms?: number } {
  const started = startedAt === undefined ? Number.NaN : Date.parse(startedAt);
  return Number.isFinite(started) ? { command_elapsed_ms: Math.max(0, Date.now() - started) } : {};
}
