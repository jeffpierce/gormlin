import type { ShellToolCall } from './transcriptModel';

type LiveCall = Extract<ShellToolCall, { kind: 'live-tool-call' }>;
const field = (value: Record<string, unknown>, key: string): unknown =>
  Object.prototype.hasOwnProperty.call(value, key) ? value[key] : undefined;
const outcomes = new Set(['ok', 'awaiting_user_submit', 'page_error', 'timeout', 'context_gone', 'cancelled',
  'result_too_large', 'refused', 'effect_uncertain', 'host_error']);

/** Only the exact invocation's host metadata is delivery evidence. Page result
 * JSON, error text and the enclosing turn's Stop are never used as authority. */
export function webmcpCallSummary(call: LiveCall): string | null {
  const source = typeof call.resultMetadata === 'object' && call.resultMetadata !== null && !Array.isArray(call.resultMetadata)
    ? call.resultMetadata as Record<string, unknown> : null;
  if (source === null || typeof call.toolCallId !== 'string' || !call.toolCallId || field(source, 'source') !== 'webmcp' || field(source, 'tool_call_id') !== call.toolCallId) return null;
  // Read only owned, known fields. Malformed or older unqualified records do
  // not gain a no-effect assertion through absent/inherited properties.
  const meta = Object.fromEntries(['delivery', 'effect_uncertain', 'settlement_observed', 'outcome', 'cause', 'is_error', 'completion_error']
    .map((key) => [key, field(source, key)]));
  if (typeof meta.delivery !== 'string' || !['not_started', 'dispatched', 'uncertain'].includes(meta.delivery) || typeof meta.effect_uncertain !== 'boolean'
    || typeof meta.settlement_observed !== 'boolean' || typeof meta.is_error !== 'boolean' || typeof meta.outcome !== 'string' || !outcomes.has(meta.outcome)) return null;
  if (meta.effect_uncertain !== (meta.delivery !== 'not_started' && !meta.settlement_observed)
    || (meta.settlement_observed && meta.delivery !== 'dispatched')) return null;
  if (meta.effect_uncertain === true) {
    const reason = meta.outcome === 'cancelled' ? 'Waiting stopped' : meta.outcome === 'timeout' ? 'Wait expired'
      : meta.outcome === 'context_gone' ? 'Page context ended' : 'Site tool outcome unresolved';
    return `${reason}; page effects remain unresolved. Do not automatically run the call again.`;
  }
  if (meta.delivery === 'not_started') return meta.outcome === 'cancelled'
    ? 'Site tool cancelled before dispatch; page execution was not started.'
    : 'Site tool was not dispatched; page execution was not started.';
  if (meta.delivery !== 'dispatched') return null;
  if (meta.completion_error === true || meta.outcome === 'host_error') return 'Site tool settled, but host completion failed. Earlier page effects may remain.';
  if (meta.outcome === 'awaiting_user_submit') return 'Form filled; waiting for you to submit it in the Browser.';
  if (meta.outcome === 'page_error') return 'Site tool returned a page error; earlier effects may remain.';
  if (meta.outcome === 'result_too_large') return 'Page replied, but its result exceeded the size limit.';
  if (meta.outcome === 'cancelled' && meta.cause === 'page_reset') return 'Page reported cancellation; earlier effects may remain.';
  if (meta.outcome === 'cancelled') return meta.settlement_observed === true
    ? 'Waiting stopped after the call settled; rollback is not confirmed.'
    : 'Waiting stopped; rollback is not confirmed.';
  return meta.is_error === true ? 'Page replied with an error.' : 'Site tool returned a result.';
}
