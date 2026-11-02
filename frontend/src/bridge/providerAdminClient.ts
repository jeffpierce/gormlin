import { ProviderTopologySchema } from './generated/providers.gen';
import type { ProviderTopology } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface ProviderAdminClient { readProviderTopology(): Promise<ProviderTopology> }

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so they are not re-validated here.
export function providerAdminRequests(request: ClientRequest): ProviderAdminClient {
  return {
    async readProviderTopology() {
      return (await request('query', ProviderTopologySchema, {}, [ProviderTopologySchema], 10_000)) as ProviderTopology;
    },
  };
}
