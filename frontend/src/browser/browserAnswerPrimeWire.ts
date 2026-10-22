import type { ConversationCoordinate, StandingRoute } from '../bridge/conversationWire';

export interface BrowserAnswerForward {
  readonly answer_id: string;
  readonly standing_route_id: string;
  readonly expected_route_revision: number;
}
export interface BrowserAnswerPrimePreparation {
  readonly forward: BrowserAnswerForward;
  readonly target: StandingRoute;
  readonly input: { readonly blocks: readonly { readonly type: 'text'; readonly text: string }[] };
}
export interface BrowserAnswerPrimeState {
  readonly answer_id: string;
  readonly source: { readonly principal_id: string; readonly conversation_id: string; readonly operation_id: string; readonly message_id: string };
  readonly state: 'not_sent' | 'sent';
  readonly destination: ConversationCoordinate;
  readonly operation_id?: string;
  readonly operation_state?: string;
  readonly accepted_at?: string;
  readonly preparation?: BrowserAnswerPrimePreparation;
}
