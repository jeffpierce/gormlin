import type { ShellToolCall } from './transcriptModel';

type LiveCall = Extract<ShellToolCall, { kind: 'live-tool-call' }>;
const field = (value: Record<string, unknown>, key: string): unknown =>
  Object.prototype.hasOwnProperty.call(value, key) ? value[key] : undefined;

/** Only host metadata for this invocation can ask the operator to check or submit the page. */
export function webmcpCallSummary(call: LiveCall): string | null {
  const source = typeof call.resultMetadata === 'object' && call.resultMetadata !== null && !Array.isArray(call.resultMetadata)
    ? call.resultMetadata as Record<string, unknown> : null;
  if (source === null || typeof call.toolCallId !== 'string' || !call.toolCallId || field(source, 'source') !== 'webmcp' || field(source, 'tool_call_id') !== call.toolCallId) return null;
  if (field(source, 'effect_uncertain') === true) return 'The page may have acted. Check it before running this again.';
  if (field(source, 'effect_uncertain') === false && field(source, 'outcome') === 'awaiting_user_submit') {
    return 'Form filled. Submit it in the Browser.';
  }
  return null;
}
