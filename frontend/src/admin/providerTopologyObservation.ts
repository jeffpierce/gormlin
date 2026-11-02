import type { ProviderTopology } from '../bridge/generated/providers.gen';

/** Shell-owned host topology observation. Refresh does not discover provider models. */
export interface ProviderTopologyObservation {
  readonly view: ProviderTopology | null;
  readonly busy: boolean;
  readonly error: string | null;
  readonly stale: boolean;
  readonly observedAt: string | null;
  readonly refresh: () => Promise<ProviderTopology>;
}
