import { SchemaPalaceRecallQuery } from './generated/palace.gen';
import type { PalaceArchive, PalaceRecallPage } from './generated/palace.gen';
import type { PalaceRequest } from './palaceTransport';

export type PalaceRecallIntent = 'current' | 'historical';
export interface PalaceRecallSingleQuery { readonly database: string; readonly query: string; readonly archive?: PalaceArchive; readonly limit?: number; readonly authority_intent?: PalaceRecallIntent }
export interface PalaceRecallManyQuery { readonly databases: readonly string[]; readonly query: string; readonly archive?: PalaceArchive; readonly limit?: number; readonly authority_intent?: PalaceRecallIntent }
export interface PalaceRecallClient {
  readonly palaceRecallSingle: (payload: PalaceRecallSingleQuery) => Promise<PalaceRecallPage>;
  readonly palaceRecallMany: (payload: PalaceRecallManyQuery) => Promise<PalaceRecallPage>;
}

// Recall embeds its query, so it arms no reply timer (null): the host's operator
// memory_embedding_timeout is its only bound, and unmount or cancel still ends it.
export function palaceRecallRequests(request: PalaceRequest): PalaceRecallClient {
  const send = async (body: Record<string, unknown>): Promise<PalaceRecallPage> =>
    (await request('query', SchemaPalaceRecallQuery, body, [SchemaPalaceRecallQuery], null)) as PalaceRecallPage;
  const options = (payload: { readonly archive?: PalaceArchive; readonly limit?: number; readonly authority_intent?: PalaceRecallIntent }) =>
    ({ archive: payload.archive ?? 'active', ...(payload.limit === undefined ? {} : { limit: payload.limit }),
      ...(payload.authority_intent === undefined ? {} : { authority_intent: payload.authority_intent }) });
  return {
    palaceRecallSingle: (payload) => send({ action: 'single', database: payload.database, query: payload.query, ...options(payload) }),
    palaceRecallMany: (payload) => send({ action: 'many', databases: [...payload.databases], query: payload.query, ...options(payload) }),
  };
}
