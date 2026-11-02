import type { ClientRequest } from './clientRequests';
import { parseRunArtifactsOpenReceipt, parseRunArtifactsReply } from './runArtifactsParsers';
import { RUN_ARTIFACTS_OPEN, RUN_ARTIFACTS_QUERY, type RunArtifactsClient } from './runArtifactsWire';

export function runArtifactsRequests(request: ClientRequest): RunArtifactsClient {
  return {
    queryRunArtifacts: async (query) => parseRunArtifactsReply(await request('query', RUN_ARTIFACTS_QUERY, { ...query }, [RUN_ARTIFACTS_QUERY], 30_000), query),
    openRunArtifact: async (command) => parseRunArtifactsOpenReceipt(await request('command', RUN_ARTIFACTS_OPEN, { ...command }, [RUN_ARTIFACTS_OPEN], 30_000), command),
  };
}
