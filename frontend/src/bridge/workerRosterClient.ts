import { WorkerRosterSchema } from './generated/workerRoster.gen';
import type { WorkerRosterPage, WorkerRosterRequest, WorkerRosterStopOutcome } from './generated/workerRoster.gen';
import type { ClientRequest } from './clientRequests';

export type { WorkerRosterPage, WorkerRosterRow, WorkerRosterState, WorkerRosterStopOutcome } from './generated/workerRoster.gen';

export interface WorkerRosterClient {
  readWorkerRoster(cursor?: string, parentConversationId?: string): Promise<WorkerRosterPage>;
  stopChild(workOriginId: string, operationId?: string): Promise<WorkerRosterStopOutcome>;
}

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function workerRosterRequests(request: ClientRequest): WorkerRosterClient {
  return {
    readWorkerRoster: async (cursor, parentConversationId) => {
      const body: WorkerRosterRequest = { limit: 50, ...(cursor ? { cursor } : {}), ...(parentConversationId ? { parent_conversation_id: parentConversationId } : {}) };
      return (await request('query', WorkerRosterSchema, { ...body }, [WorkerRosterSchema], 10_000)) as WorkerRosterPage;
    },
    stopChild: async (workOriginId, operationId) => {
      const body: WorkerRosterRequest = { action: 'stop', work_origin_id: workOriginId, ...(operationId ? { operation_id: operationId } : {}) };
      return (await request('command', WorkerRosterSchema, { ...body }, [WorkerRosterSchema], 60_000)) as WorkerRosterStopOutcome;
    },
  };
}
