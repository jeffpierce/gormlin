import type { ReactElement } from 'react';
import type { PricingSnapshot, PricingSnapshotMetadata } from '../bridge/generated/pricing.gen';
import { PricingRateTable } from './PricingRateTable';

const shown = (value: string | undefined): string => value || 'unavailable';
const when = (value: string): string => new Date(value).toLocaleString();

interface Props {
  readonly snapshot: PricingSnapshotMetadata;
  readonly detail?: PricingSnapshot;
  readonly selected: boolean;
  readonly loading: boolean;
  readonly onSelect: (id: string) => void | Promise<void>;
}

export function PricingSnapshotCard({ snapshot, detail, selected, loading, onSelect }: Props): ReactElement {
  return (
    <article className="pricing__snapshot">
      <div className="pricing__snapshotHead">
        <label>
          <input
            type="radio"
            name="pricing-snapshot"
            checked={selected}
            onChange={() => onSelect(snapshot.snapshot_id)}
          />
          Select pricing snapshot
        </label>
        {detail ? <span>{`${detail.rates.length} rate rows loaded`}</span> : null}
      </div>
      <dl>
        <div><dt>Observed</dt><dd>{when(snapshot.observed_at)}</dd></div>
        <div><dt>Effective date</dt><dd>{shown(snapshot.effective_date)}</dd></div>
        <div><dt>Currency</dt><dd>{shown(snapshot.currency)}</dd></div>
        <div>
          <dt>Official source</dt>
          <dd><a href={snapshot.source_url} target="_blank" rel="noreferrer">{snapshot.source_url}</a></dd>
        </div>
      </dl>
      <details className="pricing__technical">
        <summary>Technical details</summary>
        <dl>
          <div><dt>Snapshot</dt><dd><code>{snapshot.snapshot_id}</code></dd></div>
          <div><dt>Calculation version</dt><dd>{snapshot.calculation_version}</dd></div>
          <div><dt>Parser version</dt><dd>{snapshot.parser_version}</dd></div>
          <div><dt>Content SHA-256</dt><dd><code>{snapshot.content_sha256}</code></dd></div>
        </dl>
      </details>
      {selected && loading && <p role="status">Reading published rate rows…</p>}
      {selected && detail && <PricingRateTable snapshot={detail} />}
    </article>
  );
}
