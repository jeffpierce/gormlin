import { isObject, numberValue, stringValue, type HostReady } from './clientTypes';
import type { HostReadyPayload } from './schemas';
import type { ModelBindingId } from './wireIds';

export function readReady(value: unknown): HostReady | null {
  if (!isObject(value)) return null;
  const standing = isObject(value.standing) ? value.standing : undefined;
  const standing_agent_id = stringValue(standing?.standing_agent_id);
  const conversation_id = stringValue(standing?.conversation_id);
  const conversation_head_id = stringValue(standing?.head_id);
  const conversation_generation = numberValue(standing?.generation);
  if (!standing_agent_id || !conversation_id || !conversation_head_id || conversation_generation === undefined) return null;
  const wire = value as unknown as HostReadyPayload;
  const bindings = Array.isArray(wire.bindings)
    ? wire.bindings.map((binding) => ({ ...binding, model_binding_id: binding.model_binding_id as ModelBindingId })) : [];
  return { ...wire, bindings, standing_agent_id, conversation_id, conversation_head_id, conversation_generation };
}
