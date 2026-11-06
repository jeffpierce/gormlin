import { SchemaMS365Action, SchemaMS365Status } from './generated/ms365Mcp.gen';
import type { MS365ActionRequest, MS365Status } from './generated/ms365Mcp.gen';
import type { ClientRequest } from './clientRequests';

export type { MS365ActionRequest, MS365Status } from './generated/ms365Mcp.gen';

export interface MS365Requests {
  readonly ms365Status: () => Promise<MS365Status>;
  readonly ms365Action: (request: MS365ActionRequest) => Promise<MS365Status>;
}

// Install and verify can take minutes (npm ci, a network round trip), so the
// action allows longer than ordinary admin commands. Sign-in itself returns at
// once and the panel polls status.
export function ms365Requests(request: ClientRequest): MS365Requests {
  return {
    async ms365Status() { return (await request('query', SchemaMS365Status, {}, [SchemaMS365Status], 60_000)) as MS365Status; },
    async ms365Action(payload) { return (await request('command', SchemaMS365Action, { ...payload }, [SchemaMS365Action], 7 * 60_000)) as MS365Status; },
  };
}
