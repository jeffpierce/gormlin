import type { RecoveryContext } from '../bridge/reconnectController';
import type { ProviderTopology } from '../bridge/generated/providers.gen';

/** Shell-owned host topology observation. Refresh does not discover provider models. */
export interface ProviderTopologyObservation {
  readonly view: ProviderTopology | null;
  readonly busy: boolean;
  readonly error: string | null;
  readonly stale: boolean;
  readonly observedAt: string | null;
  readonly refresh: () => Promise<ProviderTopology>;
  readonly recover?: (context: RecoveryContext) => Promise<ProviderTopology>;
  readonly invalidate?: () => void;
}

/** The shell producer guarantees these members; legacy observation producers remain compatible. */
export interface RecoverableProviderTopologyObservation extends ProviderTopologyObservation {
  readonly recover: (context: RecoveryContext) => Promise<ProviderTopology>;
  readonly invalidate: () => void;
}
