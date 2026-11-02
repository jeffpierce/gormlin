import type { ClientRequest } from './clientRequests';
import { SchemaContextStatus } from './generated/contextStatus.gen';
import type { ContextStatusReply, ContextStatusRequest } from './generated/contextStatus.gen';

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function contextStatusRequests(request: ClientRequest) {
  return {
    readContextStatus: async (target: ContextStatusRequest) =>
      await request('query', SchemaContextStatus, { ...target }, [SchemaContextStatus]) as ContextStatusReply,
  };
}
