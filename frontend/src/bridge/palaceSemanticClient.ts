import { SchemaPalaceSemanticEmbed, SchemaPalaceSemanticSearch } from './generated/palace.gen';
import type { PalaceArchive, PalaceEmbedReceipt, PalaceEmbedRequest, PalaceSemanticPage } from './generated/palace.gen';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceSemanticSearchQuery { readonly database: string; readonly text: string; readonly archive?: PalaceArchive; readonly limit?: number }
export interface PalaceSemanticClient {
  readonly palaceSemanticEmbed: (payload: PalaceEmbedRequest) => Promise<PalaceEmbedReceipt>;
  readonly palaceSemanticSearch: (payload: PalaceSemanticSearchQuery) => Promise<PalaceSemanticPage>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen); the host validates every request. No reply
// timer is armed (null, not an omitted deadline, which would take the client's
// timeoutMs): the host's operator memory_embedding_timeout bounds the work, and
// a page-side expiry would drop the reply while the host keeps embedding.
export function palaceSemanticRequests(request: PalaceRequest): PalaceSemanticClient {
  return {
    async palaceSemanticEmbed(payload) { return (await request('command', SchemaPalaceSemanticEmbed, { ...payload }, [SchemaPalaceSemanticEmbed], null)) as PalaceEmbedReceipt; },
    async palaceSemanticSearch(payload) {
      const body = { database: payload.database, text: payload.text, archive: payload.archive ?? 'active', limit: payload.limit ?? 20 };
      return (await request('query', SchemaPalaceSemanticSearch, body, [SchemaPalaceSemanticSearch], null)) as PalaceSemanticPage;
    },
  };
}
