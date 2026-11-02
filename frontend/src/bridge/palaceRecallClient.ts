import { SchemaPalaceRecallQuery } from './generated/palace.gen';
import type { PalaceArchive, PalaceRecallPage } from './generated/palace.gen';
import { PALACE_LONG_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceRecallSingleQuery { readonly database: string; readonly query: string; readonly archive?: PalaceArchive; readonly limit?: number }
export interface PalaceRecallManyQuery { readonly databases: readonly string[]; readonly query: string; readonly archive?: PalaceArchive; readonly limit?: number }
export interface PalaceRecallClient {
  readonly palaceRecallSingle: (payload: PalaceRecallSingleQuery) => Promise<PalaceRecallPage>;
  readonly palaceRecallMany: (payload: PalaceRecallManyQuery) => Promise<PalaceRecallPage>;
}

export function palaceRecallRequests(request: PalaceRequest): PalaceRecallClient {
  const send = async (body: Record<string, unknown>): Promise<PalaceRecallPage> =>
    (await request('query', SchemaPalaceRecallQuery, body, [SchemaPalaceRecallQuery], PALACE_LONG_DEADLINE_MS)) as PalaceRecallPage;
  const options = (payload: { readonly archive?: PalaceArchive; readonly limit?: number }) =>
    ({ archive: payload.archive ?? 'active', ...(payload.limit === undefined ? {} : { limit: payload.limit }) });
  return {
    palaceRecallSingle: (payload) => send({ action: 'single', database: payload.database, query: payload.query, ...options(payload) }),
    palaceRecallMany: (payload) => send({ action: 'many', databases: [...payload.databases], query: payload.query, ...options(payload) }),
  };
}
