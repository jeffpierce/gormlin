export type PermissionTier = 'plan' | 'project' | 'full';
export type PermissionTierSource = 'conversation' | 'standing_agent' | 'admin_default' | 'fallback';

export interface ResolvedPermissionTier {
  readonly tier: PermissionTier;
  readonly source: PermissionTierSource;
  readonly config_revision: number;
}

export function parsePermissionTier(value: unknown, label: string): PermissionTier {
  if (value === 'plan' || value === 'project' || value === 'full') return value;
  throw new Error(`Malformed ${label}.`);
}

const object = (value: unknown): Record<string, unknown> => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error('Malformed composer permission tier.');
  return value as Record<string, unknown>;
};

export function parseComposerPermissionTier(value: unknown): ResolvedPermissionTier | undefined {
  if (value === undefined || value === null) return undefined;
  const row = object(value);
  if (row.tier !== 'plan' && row.tier !== 'project' && row.tier !== 'full') throw new Error('Malformed composer permission tier.tier.');
  if (row.source !== 'conversation' && row.source !== 'standing_agent' && row.source !== 'admin_default' && row.source !== 'fallback') {
    throw new Error('Malformed composer permission tier.source.');
  }
  if (!Number.isSafeInteger(row.config_revision)) throw new Error('Malformed composer permission tier.config_revision.');
  return { tier: row.tier, source: row.source, config_revision: row.config_revision as number };
}
