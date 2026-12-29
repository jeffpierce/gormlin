import { formatMoney } from './usageMoney';
import type { ReactElement } from 'react';
import type { PricingEstimate } from '../bridge/generated/pricing.gen';
import type { UsageValuationReply } from '../bridge/generated/usage.gen';
import type { UsageWindowValuation } from '../bridge/generated/usage.gen';
import { countedSummary } from './usagePartialCounts';
import { costGapText, kindGaps } from './costGapText';
import { tokenCountLabel } from './usageTokenDisplay';
import { componentQuantity } from '../pricing/componentQuantity';
import { hasOllamaEstimate, OLLAMA_RATE_PROVENANCE } from './usageOllamaProvenance';

interface ValueGroup {
  readonly kind: string;
  readonly currency: string;
  readonly amount: string;
  readonly priced: number;
  /** Requests in amount with only the part of their cost that is known. */
  readonly partial: number;
}

interface Decimal {
  readonly coefficient: bigint;
  readonly scale: number;
}

function decimal(value: string): Decimal | null {
  const match = /^(0|[1-9]\d*)(?:\.(\d+))?$/.exec(value);
  if (!match) return null;
  const fraction = match[2] ?? '';
  return { coefficient: BigInt(`${match[1]}${fraction}`), scale: fraction.length };
}

function formatDecimal(value: bigint, scale: number): string {
  const digits = value.toString().padStart(scale + 1, '0');
  if (scale === 0) return digits;
  const whole = digits.slice(0, -scale);
  const fraction = digits.slice(-scale).replace(/0+$/, '');
  return fraction ? `${whole}.${fraction}` : whole;
}

function sumAmounts(values: readonly string[]): string | null {
  const parsed = values.map(decimal);
  if (parsed.some((item) => item === null)) return null;
  const decimals = parsed as Decimal[];
  const scale = Math.max(0, ...decimals.map((item) => item.scale));
  const total = decimals.reduce(
    (sum, item) => sum + item.coefficient * 10n ** BigInt(scale - item.scale),
    0n,
  );
  return formatDecimal(total, scale);
}

function amountLabel(estimate: PricingEstimate): string {
  if (estimate.amount === null) return estimate.valued_subtotal === undefined || !estimate.currency ? 'unpriced'
    : `at least ${formatMoney(estimate.valued_subtotal, estimate.currency)}`;
  return estimate.currency
    ? `${formatMoney(estimate.amount, estimate.currency)} · ${estimate.coverage}`
    : `amount ${estimate.amount}, currency unavailable · ${estimate.coverage}`;
}

function kindLabel(kind: string | undefined): string {
  if (kind === 'api_equivalent') return 'API-equivalent value';
  if (kind === 'estimated_api_cost') return 'Estimated API cost';
  return 'Published-price value';
}

function windowAmountLabel(value: { readonly attempt_count: number; readonly unpriced_attempts: number; readonly partial_attempts?: number; readonly estimated_attempts?: number;
  readonly valued_subtotal: string; readonly valued_attempts: number; readonly currency?: string; readonly coverage: string }, gaps: readonly string[] | undefined): string {
  const amount = value.valued_attempts === 0 ? 'estimate unavailable'
    : `${value.coverage === 'complete' ? '' : 'at least '}${formatMoney(value.valued_subtotal, value.currency)}${value.coverage === 'complete' ? ' estimated' : ''}`;
  const missing = value.coverage === 'complete' ? '' : costGapText(gaps);
  return `${amount} · ${countedSummary(value)}${missing ? ` · missing: ${missing}` : ''}`;
}

function pageGroups(valuation: UsageValuationReply): { groups: readonly ValueGroup[]; unpriced: number } {
  const values = valuation.attempts.flatMap((attempt) => {
    const estimate = attempt.estimate;
    const amount = estimate?.amount ?? estimate?.valued_subtotal;
    if (!estimate || amount === undefined || estimate.currency === null) return [];
    return [{ kind: estimate.kind, currency: estimate.currency, amount, partial: estimate.amount === null }];
  });
  const keys = [...new Set(values.map((item) => `${item.kind}\u0000${item.currency}`))];
  const groups = keys.flatMap((key): ValueGroup[] => {
    const [kind, currency] = key.split('\u0000');
    const matched = values.filter((item) => item.kind === kind && item.currency === currency);
    const amount = sumAmounts(matched.map((item) => item.amount));
    return amount === null ? [] : [{ kind, currency, amount, priced: matched.length, partial: matched.filter((item) => item.partial).length }];
  });
  return { groups, unpriced: valuation.attempts.length - values.length };
}

export function UsageValuationPanel({
  valuation,
  valuationReason,
  windowValuation,
  windowValuationReason,
  shownAttemptCount,
  hasMorePages,
}: {
  readonly valuation?: UsageValuationReply;
  readonly valuationReason?: string;
  readonly windowValuation?: UsageWindowValuation;
  readonly windowValuationReason?: string;
  readonly shownAttemptCount: number;
  readonly hasMorePages: boolean;
}): ReactElement {
  const windowHasOllamaSpend = hasOllamaEstimate(windowValuation);
  // With no estimate the panel is not drawn; why the host had none goes to its log, not here.
  const windowPanel = !windowValuation ? null : <section className="usageValuation" aria-label="Published price estimates for full selected window">
    <h3>Published-price estimates for the full selected window</h3>
    <p title="These are estimates from published prices, not reported provider charges. They may omit account-specific discounts or regional pricing. Subscription API-equivalent values are shown separately from metered API cost.">Estimates from published prices, not provider charges.</p>
    {<>
        {windowValuation.estimated_api_cost && <p><strong>Estimated API cost:</strong> {windowAmountLabel(windowValuation.estimated_api_cost, kindGaps(windowValuation, 'estimated_api_cost'))}.{windowHasOllamaSpend ? ` ${OLLAMA_RATE_PROVENANCE}.` : ''}</p>}
        {windowValuation.api_equivalent && <p><strong>Subscription API-equivalent value:</strong> {windowAmountLabel(windowValuation.api_equivalent, kindGaps(windowValuation, 'api_equivalent'))}. This is not subscription spend.</p>}
        {windowValuation.models.length === 0 ? null : <ul className="usageValuation__totals">{windowValuation.models.map((model) => <li key={`${model.vendor_id}:${model.account_id}:${model.route_instance_id}:${model.vendor_model_id}:${model.kind}:${model.service_tier}:${model.currency}`}>
          <strong>{model.kind === 'estimated_api_cost' ? 'Estimated API cost' : 'API-equivalent value'}</strong> · {model.model_display_name || model.vendor_model_id} ({model.vendor_id}, {model.service_tier || 'tier unavailable'})
          {': '}{windowAmountLabel(model, model.unpriced_reasons)}
          {model.vendor_id.toLowerCase() === 'ollama' && model.intended_class === 'local' ? ' · local inference' : ''}
          {model.vendor_id.toLowerCase() === 'ollama' && model.intended_class !== 'local' && model.kind === 'estimated_api_cost' ? ` · ${OLLAMA_RATE_PROVENANCE}` : ''}
        </li>)}</ul>}
      </>}
  </section>;
  if (!valuation) return <>{windowPanel}</>;

  const { groups, unpriced } = pageGroups(valuation);
  const pageHasOllamaSpend = valuation.attempts.some((attempt) => attempt.estimate?.vendor_id.toLowerCase() === 'ollama'
    && attempt.estimate.kind === 'estimated_api_cost' && attempt.estimate.service_tier_basis !== 'local_inference');
  return (
    <>{windowPanel}<section className="usageValuation" aria-label="Values for attempts shown on this page">
      <h3>Values for attempts shown on this page</h3>
      <p>
        This panel values only the {shownAttemptCount} attempts shown here.
        {hasMorePages ? ' More attempts are available on the next evidence page.' : ''}
        {' '}It does not total the full selected account or date range.
      </p>
      {valuationReason && <p className="usageValuation__reason">Valuation note: {valuationReason}</p>}
      {groups.length === 0
        ? null
        : <ul className="usageValuation__totals">
          {groups.map((group) => (
            <li key={`${group.kind}:${group.currency}`}>
              <strong>{kindLabel(group.kind)}</strong>: {group.partial > 0 ? 'at least ' : ''}{formatMoney(group.amount, group.currency)}
              <span> · {group.priced} request(s){group.partial > 0 ? `, ${group.partial} counted in part` : ''}</span>
            </li>
          ))}
        </ul>}
      {pageHasOllamaSpend && <p>{OLLAMA_RATE_PROVENANCE}.</p>}
      {unpriced > 0 && <p>{unpriced} shown attempt(s) have no price; they are excluded from the values above.</p>}
      <div className="usageValuation__attempts">
        {valuation.attempts.map((item) => {
          const estimate = item.estimate;
          return (
            <details key={item.attempt_id} className="usageValuation__attempt">
              <summary>
                <code>{item.attempt_id}</code> · {kindLabel(estimate?.kind ?? item.kind)} ·{' '}
                {estimate ? amountLabel(estimate) : item.state}
              </summary>
              {estimate?.context_above_threshold && estimate.context_threshold_tokens !== undefined
                && <p>Over {tokenCountLabel(estimate.context_threshold_tokens)} input tokens: priced at the higher rate</p>}
              <dl>
                <div><dt>State</dt><dd>{item.state}</dd></div>
                {item.reason && <div><dt>Reason</dt><dd>{item.reason}</dd></div>}
                {item.measurement_fingerprint && <div><dt>Usage evidence fingerprint</dt><dd><code>{item.measurement_fingerprint}</code></dd></div>}
                {estimate && <>
                  <div><dt>Estimate ID</dt><dd><code>{estimate.estimate_id}</code></dd></div>
                  <div><dt>Original estimate</dt><dd>{estimate.original_estimate_id ? <code>{estimate.original_estimate_id}</code> : 'original retained estimate'}</dd></div>
                  <div><dt>Pricing snapshot</dt><dd><code>{estimate.pricing_snapshot_id ?? 'unavailable'}</code></dd></div>
                  <div><dt>Model and tier</dt><dd>{estimate.vendor_id} · <code>{estimate.vendor_model_id}</code> · {estimate.service_tier} ({estimate.service_tier_basis || 'basis unavailable'})</dd></div>
                  <div><dt>Known subtotal</dt><dd>{estimate.valued_subtotal === undefined ? 'unavailable' : formatMoney(estimate.valued_subtotal, estimate.currency)}</dd></div>
                  <div><dt>Not counted</dt><dd>{estimate.coverage === 'complete' ? 'nothing' : costGapText(estimate.missing_categories) || 'the reason was not saved'}</dd></div>
                  <div><dt>Actual provider charge</dt><dd>Not reported by published-price valuation</dd></div>
                  {estimate.vendor_id.toLowerCase() === 'ollama' && estimate.kind === 'estimated_api_cost' && estimate.service_tier_basis !== 'local_inference'
                    && <div><dt>Ollama rate basis</dt><dd>{OLLAMA_RATE_PROVENANCE}</dd></div>}
                </>}
              </dl>
              {estimate && <ul>{estimate.components.map((component, index) => (
                <li key={`${component.category}:${index}`}>
                  {component.category}: {componentQuantity(component)}
                  {' · '}{component.amount ?? 'unpriced'} · {component.coverage}
                  {component.rate_period ? ` · rate period: ${component.rate_period.replace(/_/g, '-')}` : ''}
                  {component.reason ? ` — ${component.reason}` : ''}
                </li>
              ))}</ul>}
            </details>
          );
        })}
      </div>
    </section></>
  );
}
