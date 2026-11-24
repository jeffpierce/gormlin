import { contentText } from '../shell/transcriptModel';
import type { RecoveryAttemptView, RecoveryStopReply } from './recoveryTypes';
export function actionAvailable(attempt: RecoveryAttemptView, action: RecoveryAttemptView['available_actions'][number]): boolean {
  return Array.isArray(attempt.available_actions) && attempt.available_actions.includes(action);
}
export function modelSummary(attempt: RecoveryAttemptView): string {
  return attempt.route_model?.vendor_model_id || attempt.binding?.vendor_model_id || 'Model not retained';
}
export function localInput(attempt: RecoveryAttemptView): { readonly available: boolean; readonly text: string } {
  if (!attempt.input_available || attempt.attempted_input == null) return { available: false, text: '' };
  const text = contentText(attempt.attempted_input);
  return { available: text !== '', text };
}
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}
export function recoveredText(value: unknown | null): string {
  if (value === null) return 'No recovered response was returned.';
  if (isRecord(value) && Array.isArray(value.blocks)) {
    const parts = value.blocks.flatMap((block) => {
      if (!isRecord(block)) return [];
      if ((block.type === 'text' || block.type === 'reasoning') && typeof block.text === 'string') return [block.text];
      if (block.type === 'tool_use' && isRecord(block.tool_call)) {
        return [`Tool: ${typeof block.tool_call.name === 'string' ? block.tool_call.name : 'unidentified tool'}`];
      }
      if (block.type === 'tool_result' && isRecord(block.tool_result)) {
        const detail = contentText(block.tool_result.content);
        return [block.tool_result.is_error === true ? `Tool error: ${detail}` : `Tool result: ${detail}`];
      }
      if (block.type === 'image') return ['Recovered image content'];
      return [];
    }).filter((part) => part !== '');
    if (parts.length > 0) return parts.join('\n');
  }
  const text = contentText(value);
  return text === '' ? 'Recovered response has no displayable text.' : text;
}
export function stopStatus(reply: RecoveryStopReply): string {
  const state = reply.attempt.remote_state || 'not reported';
  if (reply.terminal_notification && state === 'interrupted') return 'Provider turn terminal: interrupted. Continue from the saved conversation when ready.';
  if (reply.terminal_notification && state === 'completed') return 'Provider completed while stop was pending. Preview the completed reply before saving it.';
  if (reply.terminal_notification) return `Provider turn terminal: ${state}.`;
  if (reply.outcome === 'held') return 'Stop held; check provider state before another stop action.';
  if (reply.interrupt_acknowledged) return 'Interrupt acknowledged; terminal provider evidence has not arrived.';
  if (reply.interrupt_requested) return 'Stop requested; waiting for terminal provider evidence.';
  return 'Stop outcome not observed; check provider state before another stop action.';
}
