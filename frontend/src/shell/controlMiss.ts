import type { HostClient } from '../bridge/client';
import type { ControlMiss } from '../bridge/controlCommand';

/** A control press (Stop, Send now) got no reply within its bounded wait. The page logs it with the attempt number and
 * whether it is sending the same command once more, so a press that never reached the host is visible after the fact. */
export function reportControlMiss(client: HostClient, conversationId: string, schema: string, miss: ControlMiss): void {
  void client.uiEvent({ level: 'warn', event: 'conversation.control.no_reply', surface: 'chat', conversation_id: conversationId,
    cause: miss.cause, fields: { schema, attempt: miss.attempt, elapsed_ms: miss.elapsed_ms, decision: miss.retrying ? 'retry' : 'give_up' } }).catch(() => undefined);
}