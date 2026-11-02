import { SchemaPalaceIndexControl, SchemaPalaceIndexStart, SchemaPalaceIndexStatus } from './generated/palace.gen';
import type { PalaceIndexControl, PalaceIndexQuery, PalaceIndexRun, PalaceIndexStart, PalaceIndexStatus } from './generated/palace.gen';
import { PALACE_LONG_DEADLINE_MS, PALACE_REQUEST_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceIndexClient {
  readonly palaceIndexStart: (payload: PalaceIndexStart) => Promise<PalaceIndexRun>;
  readonly palaceIndexStatus: (payload: PalaceIndexQuery) => Promise<PalaceIndexStatus>;
  readonly palaceIndexControl: (payload: PalaceIndexControl) => Promise<PalaceIndexRun>;
}

export function palaceIndexRequests(request: PalaceRequest): PalaceIndexClient {
  return {
    async palaceIndexStart(payload) { return (await request('command', SchemaPalaceIndexStart, { ...payload }, [SchemaPalaceIndexStart], PALACE_LONG_DEADLINE_MS)) as PalaceIndexRun; },
    async palaceIndexStatus(payload) {
      const body = { database: payload.database, ...(payload.run_id ? { run_id: payload.run_id } : {}), issue_offset: payload.issue_offset ?? 0 };
      return (await request('query', SchemaPalaceIndexStatus, body, [SchemaPalaceIndexStatus], PALACE_REQUEST_DEADLINE_MS)) as PalaceIndexStatus;
    },
    async palaceIndexControl(payload) { return (await request('command', SchemaPalaceIndexControl, { ...payload }, [SchemaPalaceIndexControl], PALACE_LONG_DEADLINE_MS)) as PalaceIndexRun; },
  };
}
