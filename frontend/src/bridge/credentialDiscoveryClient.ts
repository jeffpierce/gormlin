import { CredentialDiscoverySchema } from './generated/providers.gen';
import type { CredentialDiscoverySnapshot } from './generated/providers.gen';
import type { ClientRequest } from './clientRequests';

export interface CredentialDiscoveryClient {
  /** Read what this machine already has. Rows expire with observed_at; a stale row is authority for nothing. */
  readonly readCredentialDiscovery: () => Promise<CredentialDiscoverySnapshot>;
}

export function credentialDiscoveryRequests(request: ClientRequest): CredentialDiscoveryClient {
  return {
    async readCredentialDiscovery() {
      return (await request('query', CredentialDiscoverySchema, {}, [CredentialDiscoverySchema], 15_000)) as CredentialDiscoverySnapshot;
    },
  };
}
