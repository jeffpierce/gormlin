import type { ReactElement } from 'react';
import { CodedMessage } from '../shell/CodedMessage';
import type { PricingSnapshot, PricingSnapshotMetadata, PricingVendor } from '../bridge/generated/pricing.gen';
import { pricingVendorName } from './pricingClient';
import { PricingSnapshotCard } from './PricingSnapshotCard';
import type { SnapshotHistoryRead } from './pricingHistoryState';

interface Props {
  readonly vendor: PricingVendor;
  readonly snapshots: readonly PricingSnapshotMetadata[];
  readonly read?: SnapshotHistoryRead;
  readonly cursor: string;
  readonly selectedSnapshot: string;
  readonly detail: PricingSnapshot | null;
  readonly detailBusy: string;
  readonly busy: boolean;
  readonly onSelect: (id: string) => void | Promise<void>;
  readonly onLoadMore: (vendor: PricingVendor) => void | Promise<void>;
}

export function PricingSnapshotHistory({
  vendor, snapshots, read, cursor, selectedSnapshot, detail, detailBusy, busy, onSelect, onLoadMore,
}: Props): ReactElement {
  const name = pricingVendorName(vendor);

  return (
    <section className="pricing__history" aria-label={`${name} retained pricing snapshots`}>
      <h3>{name} retained snapshots</h3>
      {!read && <p role="status">Reading retained snapshots.</p>}
      {read?.state === 'loaded' && snapshots.length === 0 && <p>No retained successful snapshot is available.</p>}
      {read?.state === 'unavailable' && (
        <p className="pricing__error" role="alert">
          {snapshots.length > 0
            ? 'Snapshot history is stale because the latest read failed; showing previously loaded snapshots. '
            : 'Snapshot history is unavailable. '}
          <CodedMessage text={read.message} />
        </p>
      )}
      {snapshots.map((snapshot) => (
        <PricingSnapshotCard
          key={snapshot.snapshot_id}
          snapshot={snapshot}
          detail={detail?.snapshot_id === snapshot.snapshot_id ? detail : undefined}
          selected={selectedSnapshot === snapshot.snapshot_id}
          onSelect={onSelect}
          loading={selectedSnapshot === snapshot.snapshot_id && detailBusy !== ''}
        />
      ))}
      {!!cursor && <button type="button" onClick={() => void onLoadMore(vendor)} disabled={busy}>Load more snapshots</button>}
    </section>
  );
}
