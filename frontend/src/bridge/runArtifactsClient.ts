import { RunArtifactsOpenSchema, RunArtifactsQuerySchema } from './generated/review.gen';
import type { RunArtifactsOpenCommand, RunArtifactsOpenReceipt, RunArtifactsQuery, RunArtifactsReply } from './generated/review.gen';
import type { ClientRequest } from './clientRequests';

export interface RunArtifactsClient {
  queryRunArtifacts(query: RunArtifactsQuery): Promise<RunArtifactsReply>;
  openRunArtifact(command: RunArtifactsOpenCommand): Promise<RunArtifactsOpenReceipt>;
}

// Replies come from Gormlin's own host and are typed by the generated wire layer.
export function runArtifactsRequests(request: ClientRequest): RunArtifactsClient {
  return {
    queryRunArtifacts: async (query) => (await request('query', RunArtifactsQuerySchema, { ...query }, [RunArtifactsQuerySchema], 30_000)) as RunArtifactsReply,
    openRunArtifact: async (command) => (await request('command', RunArtifactsOpenSchema, { ...command }, [RunArtifactsOpenSchema], 30_000)) as RunArtifactsOpenReceipt,
  };
}
