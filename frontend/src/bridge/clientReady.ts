import { isObject, numberValue, stringValue, type HostReady } from './clientTypes';
import type { HostReadyPayload } from './schemas';

export function readReady(value: unknown): HostReady | null {
  if (!isObject(value)) return null;
  const standing = isObject(value.standing) ? value.standing : undefined;
  const standing_agent_id = stringValue(standing?.standing_agent_id);
  const conversation_id = stringValue(standing?.conversation_id);
  const conversation_head_id = stringValue(standing?.head_id);
  const conversation_generation = numberValue(standing?.generation);
  if (!standing_agent_id || !conversation_id || !conversation_head_id || conversation_generation === undefined) return null;
  return { ...(value as unknown as HostReadyPayload), standing_agent_id, conversation_id, conversation_head_id, conversation_generation };
}
