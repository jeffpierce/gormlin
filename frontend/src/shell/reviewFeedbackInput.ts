type ObjectValue = Record<string, unknown>;
const object = (value: unknown): ObjectValue | undefined => typeof value === 'object' && value !== null && !Array.isArray(value) ? value as ObjectValue : undefined;
const exactKeys = (value: ObjectValue, keys: readonly string[]): boolean => Object.keys(value).length === keys.length && keys.every((key) => key in value);
const text = (value: unknown): value is string => typeof value === 'string' && value.length > 0;
const count = (value: unknown): value is number => typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;

/** Display projection only. The canonical input and its exact references stay unchanged. */
export function reviewFeedbackText(value: unknown): string | undefined {
  const item = object(value), provenance = object(item?.provenance);
  if (!item || item.origin !== 'operator' || item.source_ref !== 'review feedback' || !text(item.item_id)
    || provenance?.kind !== 'automated' || provenance.producer_kind !== 'review.feedback'
    || provenance.work_origin_id !== item.item_id || !text(provenance.producer_resource_id)
    || !text(provenance.principal_id) || !text(provenance.standing_agent_id) || !text(provenance.conversation_id)) return undefined;
  const content = object(item.content), blocks = content?.blocks;
  if (!content || !exactKeys(content, ['blocks']) || !Array.isArray(blocks) || blocks.length !== 1) return undefined;
  const block = object(blocks[0]);
  if (!block || !exactKeys(block, ['type', 'text']) || block.type !== 'text' || !text(block.text)) return undefined;
  let decoded: unknown;
  try { decoded = JSON.parse(block.text); } catch { return undefined; }
  const input = object(decoded), source = object(input?.source_set);
  if (!input || !exactKeys(input, ['schema_version', 'review_id', 'review_revision', 'review_digest', 'source_set', 'feedback'])
    || input.schema_version !== 'gormlin.review.run-feedback-input.v1' || !text(input.review_id)
    || !count(input.review_revision) || input.review_revision < 1 || !text(input.review_digest)
    || !source || !exactKeys(source, ['run_id', 'snapshot_id', 'source_set_id', 'catalog_revision', 'digest'])
    || !text(source.run_id) || !text(source.snapshot_id) || !text(source.source_set_id) || !count(source.catalog_revision) || !text(source.digest)
    || typeof input.feedback !== 'string' || input.feedback.trim() === '') return undefined;
  return input.feedback;
}

export function reviewFeedbackContent(value: unknown): unknown {
  const feedback = reviewFeedbackText(value);
  return feedback === undefined ? object(value)?.content : { blocks: [{ type: 'text', text: feedback }] };
}
