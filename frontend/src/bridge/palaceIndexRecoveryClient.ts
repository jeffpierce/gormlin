import { SchemaPalaceIndexRecovery, SchemaPalaceIndexReplayRecorded } from './generated/palace.gen';
import type { PalaceIndexRecoveryPage, PalaceIndexRecoveryQuery, PalaceIndexRecordedReplay, PalaceIndexRun } from './generated/palace.gen';
import { PALACE_REQUEST_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

// Recovery only lists or replays an explicitly selected record; the host never
// treats a missing record as a new Start or Control command.
export interface PalaceIndexRecoveryClient {
  readonly palaceIndexRecovery: (query: PalaceIndexRecoveryQuery) => Promise<PalaceIndexRecoveryPage>;
  readonly palaceIndexReplayRecorded: (request: PalaceIndexRecordedReplay) => Promise<PalaceIndexRun>;
}

export function palaceIndexRecoveryRequests(request: PalaceRequest): PalaceIndexRecoveryClient {
  return {
    async palaceIndexRecovery(query) { return (await request('query', SchemaPalaceIndexRecovery, { ...query }, [SchemaPalaceIndexRecovery], PALACE_REQUEST_DEADLINE_MS)) as PalaceIndexRecoveryPage; },
    async palaceIndexReplayRecorded(payload) { return (await request('command', SchemaPalaceIndexReplayRecorded, { ...payload }, [SchemaPalaceIndexReplayRecorded], PALACE_REQUEST_DEADLINE_MS)) as PalaceIndexRun; },
  };
}
