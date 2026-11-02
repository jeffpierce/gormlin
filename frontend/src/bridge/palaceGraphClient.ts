import { SchemaPalaceGraphMutate, SchemaPalaceGraphQuery } from './generated/palace.gen';
import type { PalaceGraphMutation, PalaceGraphPage, PalaceGraphQuery, PalaceGraphReceipt } from './generated/palace.gen';
import { PALACE_REQUEST_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceGraphClient {
  readonly palaceGraphQuery: (payload: PalaceGraphQuery) => Promise<PalaceGraphPage>;
  readonly palaceGraphMutate: (payload: PalaceGraphMutation) => Promise<PalaceGraphReceipt>;
}

const bytes = (value: string): number => new TextEncoder().encode(value).length;
const validID = (value: number): boolean => Number.isSafeInteger(value) && value > 0;

/** Pre-flight check so an operator gets a specific message before the round trip; the host validates again. */
export function validateGraphMutation(payload: PalaceGraphMutation): void {
  if (!payload.command_id.trim() || bytes(payload.command_id) > 128 ||
    !payload.database.trim() || payload.database !== payload.database.trim() || bytes(payload.database) > 256 ||
    !validID(payload.source_id) || !validID(payload.target_id) || !payload.relation_type.trim() || bytes(payload.relation_type) > 256 ||
    typeof payload.bidirectional !== 'boolean' || (payload.action !== 'link' && payload.action !== 'unlink')) {
    throw new Error('Invalid Palace relationship command. Check the database, target and relation.');
  }
  if (payload.action === 'link' ? typeof payload.strength !== 'number' || !Number.isFinite(payload.strength) || payload.strength < 0 : payload.strength !== undefined) {
    throw new Error('Invalid Palace relationship strength. Link requires a finite nonnegative strength; unlink omits it.');
  }
}

export function palaceGraphRequests(request: PalaceRequest): PalaceGraphClient {
  return {
    async palaceGraphQuery(payload) { return (await request('query', SchemaPalaceGraphQuery, { ...payload }, [SchemaPalaceGraphQuery], PALACE_REQUEST_DEADLINE_MS)) as PalaceGraphPage; },
    async palaceGraphMutate(payload) {
      validateGraphMutation(payload);
      return (await request('command', SchemaPalaceGraphMutate, { ...payload }, [SchemaPalaceGraphMutate], PALACE_REQUEST_DEADLINE_MS)) as PalaceGraphReceipt;
    },
  };
}
