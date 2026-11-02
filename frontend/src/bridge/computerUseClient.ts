import { SchemaComputerUse } from './generated/computerUse.gen';
import type { ComputerUseRequest, ComputerUseState, ComputerUseStatusReply } from './generated/computerUse.gen';
import type { ClientRequest } from './clientRequests';

export type { ComputerUseState } from './generated/computerUse.gen';

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function computerUseRequests(request: ClientRequest) {
  const send = async (kind: 'query' | 'command', payload: ComputerUseRequest): Promise<ComputerUseState> =>
    ((await request(kind, SchemaComputerUse, { ...payload }, [SchemaComputerUse], 10_000)) as ComputerUseStatusReply).state;
  return {
    computerUseStatus: (): Promise<ComputerUseState> => send('query', { action: 'status' }),
    computerUseStop(): Promise<ComputerUseState> {
      if (typeof globalThis.crypto?.randomUUID !== 'function') return Promise.reject(new Error('Cannot stop computer use: crypto.randomUUID is unavailable.'));
      return send('command', { action: 'stop', command_id: globalThis.crypto.randomUUID() });
    },
  };
}
