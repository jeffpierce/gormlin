import { hasActiveConversationWork, type ConversationController } from './conversationControllerState';

/** Whether the composer should offer Stop. Extends the observed-operation
 * rule to cover the gap between an operator send and the controller first
 * seeing the host's operation: a local submission in flight, an inbox item
 * the host has not yet dispatched, and a delivered item whose operation the
 * controller has not yet observed. `awaiting` holds operation ids of items
 * seen going delivered in this session; an id stops counting once any
 * operation or transcript row carries it, so it cannot stay busy forever. */
export function hasComposerBusy(item: ConversationController | null | undefined, submitting: boolean,
  awaiting: ReadonlySet<string>): boolean {
  if (!item) return false;
  if (hasActiveConversationWork(item) || submitting) return true;
  if (item.inbox.some((row) => row.state === 'pending' || row.state === 'preparing')) return true;
  return item.inbox.some((row) => row.state === 'delivered' && row.operation_id !== undefined
    && awaiting.has(row.operation_id)
    && !item.operations.some((operation) => operation.operationId === row.operation_id)
    && !item.messages.some((message) => message.chronology?.operationId === row.operation_id));
}
