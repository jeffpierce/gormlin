import type { ConfigView, PermissionTier, PermissionTierSource } from './generated/config.gen';

export type { PermissionTier, PermissionTierSource };

/** The tier a conversation's composer runs under. The host stamps an integer config revision on it; a conversation edit is applied against exactly that revision. */
export interface ResolvedPermissionTier {
  readonly tier: PermissionTier;
  readonly source: PermissionTierSource;
  readonly config_revision: number;
}

/** The composer tier of a config read, or null when the host sent none or stamped it with a non-integer revision. */
export function composerPermissionTier(config: ConfigView): ResolvedPermissionTier | null {
  const tier = config.composer_permission_tier;
  if (tier === undefined || typeof tier.config_revision !== 'number' || !Number.isSafeInteger(tier.config_revision)) return null;
  return { tier: tier.tier, source: tier.source, config_revision: tier.config_revision };
}
