type ObjectValue = Record<string, unknown>;
const object = (value: unknown): ObjectValue => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : {};

/** Validate existing reference coordinates; the host resolves their canonical
 * report content. Never infer a final report from response position or prose. */
export function childResultFinalReportContent(value: unknown): unknown {
  const observed = object(value), ref = object(observed.final_assistant_report);
  const working = ref.kind === 'working_turn' && Number.isSafeInteger(ref.working_turn_sequence)
    && Number(ref.working_turn_sequence) >= 0 && ref.provider_item_ids === undefined;
  const provider = ref.kind === 'provider_items' && ref.working_turn_sequence === undefined && Array.isArray(ref.provider_item_ids)
    && ref.provider_item_ids.length > 0 && ref.provider_item_ids.every((id) => typeof id === 'string' && id !== '')
    && new Set(ref.provider_item_ids).size === ref.provider_item_ids.length;
  if (!working && !provider) return undefined;
  const content = object(observed.final_assistant_content);
  return Array.isArray(content.blocks) ? content : undefined;
}
