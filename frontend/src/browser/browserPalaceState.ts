import type { BrowserAnswerPalacePayload, BrowserAnswerPalaceReceipt, BrowserAnswerPalaceSource } from './browserSchemas';

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null;
}
function source(value: unknown): BrowserAnswerPalaceSource | null {
  if (!record(value) || typeof value.principal_id !== 'string' || typeof value.conversation_id !== 'string'
    || typeof value.operation_id !== 'string' || typeof value.message_id !== 'string'
    || value.principal_id.trim() === '' || value.conversation_id.trim() === '' || value.operation_id.trim() === '' || value.message_id.trim() === '') return null;
  return { principal_id: value.principal_id, conversation_id: value.conversation_id, operation_id: value.operation_id, message_id: value.message_id };
}
function receipt(value: unknown): BrowserAnswerPalaceReceipt | undefined {
  if (!record(value) || typeof value.source_key !== 'string' || typeof value.payload_digest !== 'string'
    || typeof value.database !== 'string' || typeof value.memory_id !== 'number' || !Number.isSafeInteger(value.memory_id) || value.memory_id <= 0
    || typeof value.receipt_id !== 'string' || value.receipt_id.trim() === '' || typeof value.saved_at !== 'string' || Number.isNaN(Date.parse(value.saved_at))
    || typeof value.verified_at !== 'string' || Number.isNaN(Date.parse(value.verified_at)) || value.source_key.trim() === '' || value.payload_digest.trim() === '' || value.database.trim() === '') return undefined;
  return { source_key: value.source_key, payload_digest: value.payload_digest, database: value.database, memory_id: value.memory_id,
    receipt_id: value.receipt_id, saved_at: value.saved_at, verified_at: value.verified_at };
}

export function readAnswerPalace(value: unknown): BrowserAnswerPalacePayload | null {
  if (!record(value) || typeof value.answer_id !== 'string' || source(value.source) === null
    || typeof value.source_key !== 'string' || typeof value.payload_digest !== 'string' || typeof value.database !== 'string'
    || !['unsaved', 'pending', 'saved', 'failed', 'unavailable'].includes(value.state as string)) return null;
  const parsedSource = source(value.source);
  if (parsedSource === null) return null;
  const parsedReceipt = value.receipt === undefined || value.receipt === null ? undefined : receipt(value.receipt);
  if (value.receipt !== undefined && value.receipt !== null && parsedReceipt === undefined) return null;
  if (value.state === 'saved' && parsedReceipt === undefined) return null;
  if (parsedReceipt !== undefined && (parsedReceipt.source_key !== value.source_key || parsedReceipt.payload_digest !== value.payload_digest || parsedReceipt.database !== value.database)) return null;
  return { answer_id: value.answer_id, source: parsedSource, source_key: value.source_key, payload_digest: value.payload_digest,
    database: value.database, state: value.state as BrowserAnswerPalacePayload['state'], receipt: parsedReceipt,
    error_code: typeof value.error_code === 'string' ? value.error_code : undefined, error: typeof value.error === 'string' ? value.error : undefined };
}
