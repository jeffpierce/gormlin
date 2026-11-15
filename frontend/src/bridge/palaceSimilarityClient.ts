import { SchemaPalaceSimilarityTask } from './generated/palace.gen';
import type { PalaceSimilarityTaskRequest, PalaceSimilarityTaskReply } from './generated/palace.gen';
import { PALACE_REQUEST_DEADLINE_MS } from './palaceConstants';
import type { PalaceRequest } from './palaceTransport';

export interface PalaceSimilarityClient {
  readonly palaceSimilarityTask: (request: PalaceSimilarityTaskRequest) => Promise<PalaceSimilarityTaskReply>;
}

// Only short control/observation messages have a deadline. The actual
// calculation is owned by the host task until completion or explicit Stop.
export function palaceSimilarityRequests(request: PalaceRequest): PalaceSimilarityClient {
  return { async palaceSimilarityTask(payload) {
    const kind = payload.action === 'read' ? 'query' : 'command';
    return await request(kind, SchemaPalaceSimilarityTask, { ...payload }, [SchemaPalaceSimilarityTask], PALACE_REQUEST_DEADLINE_MS) as PalaceSimilarityTaskReply;
  } };
}
