import { SourceModelsSchema } from './generated/providers.gen';
import type { SourceModelsReply, SourceModelsRequest } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface SourceModelsClient {
  /** List one discovered source's or enrolled account's models. A returned model is a candidate to pick, not a binding. */
  readonly listSourceModels: (input: SourceModelsRequest) => Promise<SourceModelsReply>;
}

export function sourceModelsRequests(request: ClientRequest): SourceModelsClient {
  return {
    async listSourceModels(input) {
      return (await request('command', SourceModelsSchema, { ...input }, [SourceModelsSchema], 25_000)) as SourceModelsReply;
    },
  };
}
