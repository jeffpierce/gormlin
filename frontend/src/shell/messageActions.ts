import { reportActiveUIEvent } from '../diagnostic/uiEvent';

/** A safety-stop resend is an explicit operator action tied to its source row. */
export interface SendAgainReceipt {
  readonly sourceMessageId: string;
  readonly conversationId?: string;
  readonly contentBlocks: readonly Record<string, unknown>[];
  readonly onOperationId: (operationId: string) => void;
  readonly onFailure: () => void;
}

export interface SendAgainIntent extends SendAgainReceipt {
  readonly cause: 'operator_after_safety_stop';
}

export interface SendAgainActionRequest extends SendAgainReceipt {
  readonly text: string;
}

export type SendAgainAction = (request: SendAgainActionRequest) => string | null;
type Send = (text: string, interrupt: boolean, intent?: SendAgainIntent) => string | null;

/** Shared failed-message action used by transcript context menus and row controls. */
export function sendAgain(text: string, send: Send, receipt?: SendAgainReceipt): string | null {
  if (receipt === undefined) return send(text, false);
  let reported = false;
  const intent: SendAgainIntent = {
    ...receipt,
    cause: 'operator_after_safety_stop',
    onOperationId: (operationId) => {
      if (!reported) {
        reported = true;
        reportActiveUIEvent({ level: 'info', event: 'conversation.send_again', surface: 'chat',
          operation_id: operationId, conversation_id: receipt.conversationId,
          cause: 'operator_after_safety_stop',
          fields: { module: 'conversation', source_message_id: receipt.sourceMessageId, decision: 'operation_assigned' } });
      }
      receipt.onOperationId(operationId);
    },
  };
  return send(text, false, intent);
}
