import { ProviderModelsReadSchema, ProviderModelsRefreshSchema } from './generated/providers.gen';
import type { BindingCoordinate, ProviderModelsReply, ProviderModelsRequest } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface ProviderModelsClient {
  readonly readProviderModels: (binding: BindingCoordinate) => Promise<ProviderModelsReply>;
  readonly refreshProviderModels: (binding: BindingCoordinate, expected_revision: number) => Promise<ProviderModelsReply>;
}

export function providerModelsRequests(request: ClientRequest): ProviderModelsClient {
  return {
    async readProviderModels(binding) {
      const payload: ProviderModelsRequest = { binding };
      return (await request('query', ProviderModelsReadSchema, { ...payload }, [ProviderModelsReadSchema], 10_000)) as ProviderModelsReply;
    },
    async refreshProviderModels(binding, expected_revision) {
      const payload: ProviderModelsRequest = { binding, expected_revision };
      return (await request('command', ProviderModelsRefreshSchema, { ...payload }, [ProviderModelsRefreshSchema], 45_000)) as ProviderModelsReply;
    },
  };
}
