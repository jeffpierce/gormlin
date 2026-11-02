import type { PolicyParkView } from '../bridge/generated/policyPark.gen';
import type { WaitingReply } from './conversationWaitingReply';

/** A waiting reply whose exact operation is parked awaits the operator, not the model. */
export function withParkedRuling(waiting: WaitingReply | null, conversationId: string | undefined,
  parks: readonly PolicyParkView[] | undefined): WaitingReply | null {
  if (waiting === null) return null;
  const park = parks?.find((candidate) => candidate.state === 'parked' && candidate.operation_id === waiting.operationId
    && (conversationId === undefined || candidate.conversation_id === conversationId));
  return park ? { ...waiting, parkId: park.park_id } : waiting;
}
