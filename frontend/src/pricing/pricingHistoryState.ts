import type { PricingSnapshotMetadata } from '../bridge/generated/pricing.gen';

export type SnapshotHistoryRead =
  | { readonly state: 'loaded' }
  | { readonly state: 'unavailable'; readonly message: string };

export function mergeSnapshotRows(preferred: readonly PricingSnapshotMetadata[], retained: readonly PricingSnapshotMetadata[]): PricingSnapshotMetadata[] {
  const rows = new Map<string, PricingSnapshotMetadata>();
  for (const row of [...preferred, ...retained]) if (!rows.has(row.snapshot_id)) rows.set(row.snapshot_id, row);
  return [...rows.values()];
}
