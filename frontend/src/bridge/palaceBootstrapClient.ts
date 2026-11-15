import { SchemaPalaceBootstrap } from './generated/palace.gen';
import type { PalaceBootstrapRequest, PalaceBootstrapResponse } from './generated/palace.gen';
import type { PalaceRequest } from './palaceTransport';
import { PALACE_LONG_DEADLINE_MS } from './palaceConstants';

export interface PalaceBootstrapClient {
  readonly palaceBootstrap: (payload: PalaceBootstrapRequest) => Promise<PalaceBootstrapResponse>;
}
export function palaceBootstrapRequests(request: PalaceRequest): PalaceBootstrapClient {
  return { async palaceBootstrap(payload) {
    return await request('query', SchemaPalaceBootstrap, { ...payload }, [SchemaPalaceBootstrap], PALACE_LONG_DEADLINE_MS) as PalaceBootstrapResponse;
  } };
}
