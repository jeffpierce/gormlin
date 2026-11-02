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
  if (!record(value) || typeof value.database !== 'string' || value.database.trim() === ''
    || typeof value.memory_id !== 'number' || !Number.isSafeInteger(value.memory_id) || value.memory_id <= 0) return undefined;
  return { database: value.database, memory_id: value.memory_id };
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
  return { answer_id: value.answer_id, source: parsedSource, source_key: value.source_key, payload_digest: value.payload_digest,
    database: value.database, state: value.state as BrowserAnswerPalacePayload['state'], receipt: parsedReceipt,
    error_code: typeof value.error_code === 'string' ? value.error_code : undefined, error: typeof value.error === 'string' ? value.error : undefined };
}
