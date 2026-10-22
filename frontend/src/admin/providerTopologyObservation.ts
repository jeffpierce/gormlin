import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';

/** Shell-owned host topology observation. Refresh does not discover provider models. */
export interface ProviderTopologyObservation {
  readonly view: ProviderTopologyPayload | null;
  readonly busy: boolean;
  readonly error: string | null;
  readonly stale: boolean;
  readonly observedAt: string | null;
  readonly refresh: () => Promise<ProviderTopologyPayload>;
}
