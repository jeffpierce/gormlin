import { SchemaUIEvent } from './generated/uiEvent.gen';
import type { UIEvent, UIEventAck } from './generated/uiEvent.gen';
import type { ClientRequest } from './clientRequests';

export type { UIEventLevel, UISurface } from './generated/uiEvent.gen';
export type UIEventInput = UIEvent;
export type UIEventReply = UIEventAck;

const sensitive = /(token|secret|password|credential|authorization|api[_-]?key|cookie)/i;
const credentialValue = /(bearer\s+\S+|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,})/ig;
const scrub = (value: string): string => value.replace(credentialValue, '[REDACTED]');

// The page bounds and redacts what it sends; the host validates it again.
function bounded(input: UIEventInput): UIEventInput {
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

export function uiEventRequests(request: ClientRequest) {
  return { async uiEvent(input: UIEventInput): Promise<UIEventReply> {
    return (await request('command', SchemaUIEvent, { ...bounded(input) }, [SchemaUIEvent], 10_000)) as UIEventReply;
  } };
}
