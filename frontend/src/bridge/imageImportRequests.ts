import { Schema } from './schemas';
import type { ImageImportReply, ImageImportRequest } from './imageImportWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

function asReply(value: unknown): ImageImportReply {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed image import reply.');
  const row = value as Record<string, unknown>;
  if (typeof row.upload_id !== 'string' || typeof row.state !== 'string' || typeof row.offset !== 'number') throw new Error('Image import reply is missing upload state.');
  return row as unknown as ImageImportReply;
}

export interface ImageImportClient { readonly imageImport: (payload: ImageImportRequest) => Promise<ImageImportReply>; }

export function imageImportRequests(request: Request): ImageImportClient {
  return { imageImport: (payload) => request('command', Schema.ImageImport,
    payload as unknown as Record<string, unknown>, [Schema.ImageImport], payload.action === 'status' ? 10_000 : 30_000).then(asReply) };
}
