import type { ReactElement } from 'react';
import type { PricingSnapshotMetadata, PricingStatus, PricingVendor } from '../bridge/generated/pricing.gen';
import { pricingVendorName } from './pricingClient';

const when = (value: string | undefined): string => value ? new Date(value).toLocaleString() : 'unavailable';
const shown = (value: string | undefined): string => value || 'unavailable';

interface Props {
  readonly vendor: PricingVendor;
  readonly status?: PricingStatus;
  readonly lastGood?: PricingSnapshotMetadata;
  readonly busy: boolean;
  readonly onRefresh: (vendor: PricingVendor) => void;
}

export function PricingSourceCard({ vendor, status, lastGood, busy, onRefresh }: Props): ReactElement {
  const name = pricingVendorName(vendor);
  return (
    <article>
      <div className="pricing__sourceHead">
        <h3>{name}</h3>
        <button type="button" onClick={() => onRefresh(vendor)} disabled={busy}>Refresh official source</button>
      </div>
      <dl>
        <div><dt>Current observation</dt><dd>{shown(status?.state)}</dd></div>
        <div><dt>Last observed</dt><dd>{when(status?.last_observed_at)}</dd></div>
        <div>
          <dt>Last successful snapshot</dt>
          <dd>{when(status?.last_success_at)} · <code>{shown(lastGood?.snapshot_id ?? status?.snapshot_id)}</code></dd>
        </div>
        <div>
          <dt>Last refresh failure</dt>
          <dd>
            {status?.state === 'refresh_failed'
              ? `${shown(status.failure_code)} · ${shown(status.failure_cause)}`
              : 'none reported by latest observation'}
          </dd>
        </div>
        <div><dt>Effective date</dt><dd>{shown(status?.effective_date)}</dd></div>
        <div><dt>Parser</dt><dd>{shown(status?.parser_version)}</dd></div>
        <div>
          <dt>Source URL</dt>
          <dd>
            {status?.source_url
              ? <a href={status.source_url} target="_blank" rel="noreferrer">{status.source_url}</a>
              : 'unavailable'}
          </dd>
        </div>
        {lastGood?.rules?.map((rule) => (
          <div key={rule.name}>
            <dt>Also relied on</dt>
            <dd>"{rule.text}" <a href={rule.source_url} target="_blank" rel="noreferrer">{rule.source_url}</a></dd>
          </div>
        ))}
      </dl>
    </article>
  );
}
