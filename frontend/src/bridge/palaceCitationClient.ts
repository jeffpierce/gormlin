import { SchemaPalaceCitationsQuery } from './generated/palace.gen';
import type { PalaceCitationsQuery, PalaceCitationsReply } from './generated/palace.gen';
import { PALACE_LONG_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceCitationClient {
  readonly palaceCitations: (payload: PalaceCitationsQuery) => Promise<PalaceCitationsReply>;
}

export function palaceCitationRequests(request: PalaceRequest): PalaceCitationClient {
  return {
    async palaceCitations(payload) {
      return (await request('query', SchemaPalaceCitationsQuery, { ...payload },
        [SchemaPalaceCitationsQuery], PALACE_LONG_DEADLINE_MS)) as PalaceCitationsReply;
    },
  };
}
