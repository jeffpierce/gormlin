import type { ReactElement } from 'react';
import type { PricingEstimate } from '../bridge/generated/pricing.gen';
import { componentQuantity } from './componentQuantity';
import { costGapText } from '../usage/costGapText';

const shown = (value: string | undefined): string => value || 'unavailable';
const when = (value: string): string => new Date(value).toLocaleString();

interface Props {
  readonly estimate: PricingEstimate;
  readonly title: string;
}

function estimateKind(kind: string): string {
  if (kind === 'api_equivalent') return 'API-equivalent counterfactual value';
  if (kind === 'estimated_api_cost') return 'Estimated API cost';
  return `Unrecognized estimate kind: ${kind}`;
}

export function PricingEstimateCard({ estimate, title }: Props): ReactElement {
  const amount = estimate.amount === null
    ? estimate.valued_subtotal === undefined ? 'unpriced' : `at least ${estimate.valued_subtotal} ${shown(estimate.currency ?? undefined)}`
    : `${estimate.amount} ${shown(estimate.currency ?? undefined)}`;
  const subtotal = estimate.valued_subtotal === undefined
    ? 'unavailable'
    : `${estimate.valued_subtotal} ${shown(estimate.currency ?? undefined)}`;

  return (
    <section className="pricing__estimate">
      <h3>{title}</h3>
      <p className="pricing__estimateKind">{estimateKind(estimate.kind)}</p>
      {estimate.vendor_id === 'ollama' && estimate.kind === 'estimated_api_cost' && estimate.service_tier_basis !== 'local_inference'
        && <p>estimated from Ollama's published rates, not an actual charge</p>}
      <dl>
        <div><dt>Estimate</dt><dd><code>{estimate.estimate_id}</code></dd></div>
        <div>
          <dt>Original estimate</dt>
          <dd>{estimate.original_estimate_id ? <code>{estimate.original_estimate_id}</code> : 'this is the original estimate'}</dd>
        </div>
        <div><dt>Usage attempt</dt><dd><code>{estimate.attempt_id}</code></dd></div>
        <div><dt>Attempt evidence fingerprint</dt><dd><code>{shown(estimate.measurement_fingerprint)}</code></dd></div>
        <div><dt>Model</dt><dd>{estimate.vendor_id} · <code>{estimate.vendor_model_id}</code> · {estimate.model_display_name}</dd></div>
        <div><dt>Service tier</dt><dd>{estimate.service_tier} · basis: {shown(estimate.service_tier_basis)}</dd></div>
        <div><dt>Pricing snapshot</dt><dd><code>{shown(estimate.pricing_snapshot_id)}</code></dd></div>
        <div><dt>Valued amount</dt><dd>{amount} · {estimate.coverage}</dd></div>
        <div><dt>Known subtotal</dt><dd>{subtotal}</dd></div>
        <div><dt>Not counted</dt><dd>{costGapText(estimate.missing_categories) || 'nothing'}</dd></div>
        <div><dt>Calculation</dt><dd>{estimate.calculation_version} · {when(estimate.calculated_at)}</dd></div>
        <div><dt>Actual provider charge</dt><dd>Unavailable from published pricing evidence</dd></div>
      </dl>
      <details>
        <summary>Inspect valuation components</summary>
        <ul>
          {estimate.components.map((item, index) => (
            <li key={`${item.category}:${index}`}>
              {item.category}: {componentQuantity(item)}
              {/* A per-item price (an image) has no per-million rate; its unit price is in the quantity. */}
              {item.units === undefined || item.price_per_million_tokens ? <>{' · '}{item.price_per_million_tokens ?? 'unpriced'} per million</> : null}
              {' · '}{item.amount ?? 'unpriced'} · {item.coverage}
              {item.rate_period ? ` · rate period: ${item.rate_period.replace(/_/g, '-')}` : ''}
              {item.rate_basis ? ` · rate basis: ${item.rate_basis.replace(/_/g, ' ')}` : ''}
              {item.reason ? ` — ${item.reason}` : ''}
            </li>
          ))}
        </ul>
      </details>
    </section>
  );
}
