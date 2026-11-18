import { SourceModelsSchema, SourceModelsReadSchema } from './generated/providers.gen';
import type { SourceModelsReply, SourceModelsRequest, SourceModelsReadRequest, SourceModelsReadReply } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export type { SourceModelsReadRequest, SourceModelsReadReply } from './generated/providers.gen';

export interface SourceModelsClient {
  readonly readSourceModels: (input: SourceModelsReadRequest) => Promise<SourceModelsReadReply>;
  /** List one discovered source's or enrolled account's models. A returned model is a candidate to pick, not a binding. */
  readonly listSourceModels: (input: SourceModelsRequest) => Promise<SourceModelsReply>;
}

export function sourceModelsRequests(request: ClientRequest): SourceModelsClient {
  return {
    async readSourceModels(input) {
      return (await request('query', SourceModelsReadSchema, { ...input }, [SourceModelsReadSchema], 10_000)) as SourceModelsReadReply;
    },
    async listSourceModels(input) {
      return (await request('command', SourceModelsSchema, { ...input }, [SourceModelsSchema], 25_000)) as SourceModelsReply;
    },
  };
}
