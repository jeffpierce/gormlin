import { SchemaImageImport } from './generated/imageImport.gen';
import type { ImageImportReply, ImageImportRequest } from './generated/imageImport.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, schemas: readonly string[], deadlineMs?: number) => Promise<unknown>;

export interface ImageImportClient { readonly imageImport: (payload: ImageImportRequest) => Promise<ImageImportReply>; }

export function imageImportRequests(request: Request): ImageImportClient {
  return { imageImport: async (payload) => (await request('command', SchemaImageImport, { ...payload },
    [SchemaImageImport], payload.action === 'status' ? 10_000 : 30_000)) as ImageImportReply };
}
