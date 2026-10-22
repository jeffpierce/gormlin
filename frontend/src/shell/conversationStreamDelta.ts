type ObjectValue = Record<string, unknown>;
export type ProviderTextPhase = 'commentary' | 'partial_answer' | 'final_answer';

export interface StreamTextDelta {
  readonly text: string;
  readonly itemId: string;
  readonly phase?: ProviderTextPhase;
}

const object = (value: unknown): ObjectValue => typeof value === 'object' && value !== null && !Array.isArray(value)
  ? value as ObjectValue : {};

function phase(value: unknown): ProviderTextPhase | undefined {
  return value === 'commentary' || value === 'partial_answer' || value === 'final_answer' ? value : undefined;
}

function itemId(value: unknown, fallback: string): string {
  return typeof value === 'string' && value !== '' ? value : fallback;
}

/** Canonical deltas carry ordered typed blocks. The legacy text field remains
 * accepted only when the canonical blocks carrier is absent, never alongside it. */
export function streamTextDeltas(event: ObjectValue, eventType: string): StreamTextDelta[] {
  const delta = object(event.delta);
  const eventItem = typeof event.provider_item_id === 'string' ? event.provider_item_id : '';
  const eventPhase = phase(event.provider_phase);
  if (Array.isArray(delta.blocks)) {
    const blockType = eventType === 'reasoning.delta' ? 'reasoning' : 'text';
    const parts = delta.blocks.flatMap((raw): StreamTextDelta[] => {
      const block = object(raw);
      return block.type === blockType && typeof block.text === 'string'
        ? [{ text: block.text, itemId: itemId(block.provider_item_id, eventItem),
          phase: phase(block.provider_phase) ?? eventPhase }]
        : [];
    });
    if (parts.length > 0) return parts;
    return eventType === 'content.delta' && eventItem !== '' && eventPhase !== undefined
      ? [{ text: '', itemId: eventItem, phase: eventPhase }] : [];
  }
  return typeof delta.text === 'string'
    ? [{ text: delta.text, itemId: eventItem, phase: eventPhase }] : [];
}
