import { Schema } from './schemaNames';
import type { UIEventInput, UIEventReply } from './uiEventClient';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
const sensitive = /(token|secret|password|credential|authorization|api[_-]?key|cookie)/i;
const credentialValue = /(bearer\s+\S+|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,})/ig;
const scrub = (value: string): string => value.replace(credentialValue, '[REDACTED]');

function bounded(input: UIEventInput): Record<string, unknown> {
  const fields: Record<string, string | number | boolean | null> = {};
  Object.entries(input.fields ?? {}).slice(0, 16).forEach(([key, value]) => {
    // A context-menu token is a small integer counter, not a credential; the host allows it too.
    const menuToken = key === 'token' && typeof value === 'number' && input.event.startsWith('shell.context_menu.');
    if (sensitive.test(key) && !menuToken) return;
    const name = key.slice(0, 64);
    fields[name] = typeof value === 'string' ? scrub(value.slice(0, 256) + (value.length > 256 ? '…[truncated]' : '')) : value;
  });
  return {
    level: input.level, event: input.event.slice(0, 64),
    ...(input.surface ? { surface: input.surface } : {}),
    ...(input.operation_id ? { operation_id: input.operation_id.slice(0, 128) } : {}),
    ...(input.conversation_id ? { conversation_id: input.conversation_id.slice(0, 128) } : {}),
    ...(input.cause ? { cause: scrub(input.cause.slice(0, 512) + (input.cause.length > 512 ? '…[truncated]' : '')) } : {}),
    ...(Object.keys(fields).length ? { fields } : {}),
  };
}

export function uiEventRequests(request: Request) {
  return { async uiEvent(input: UIEventInput): Promise<UIEventReply> {
    if (!/^[a-z0-9._-]{1,64}$/.test(input.event)) throw new Error('Invalid UI event name.');
    if (!['debug', 'info', 'warn', 'error'].includes(input.level)) throw new Error('Invalid UI event level.');
    const value = await request('command', Schema.UIEvent, bounded(input), [Schema.UIEvent], 10_000);
    if (!value || typeof value !== 'object' || Array.isArray(value) || Object.keys(value).length !== 0) throw new Error('Malformed UI event acknowledgement.');
    return value as UIEventReply;
  } };
}
