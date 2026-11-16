import type { AlertMoneyCeiling, AlertCeiling } from '../bridge/generated/alerts.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';
import { requestTargetScope } from '../admin/requestTargetWords';
import { dateText } from './DAGJobsShared';
import { LANE_FILL, moneyText, withPeriod } from './ceilingPeriod';

/** A money lane's action on reaching its limit: the lane is metered, so new work stops and the DAG parks as a hold. */
const STOP_AND_PARK = 'Stop dispatching new tasks, park the DAG as a hold.';

const percent = (used: string, limit: string): number | undefined => {
  if (!isFiniteMoneyDecimal(used) || !isFiniteMoneyDecimal(limit)) return undefined;
  if (compareMoneyDecimals(limit, '0') === 0) return 100;
  const parts = (raw: string) => { const [whole, fraction = ''] = raw.split('.'); return { digits: BigInt(`${whole}${fraction}`), scale: fraction.length }; };
  const a = parts(used), b = parts(limit), scale = Math.max(a.scale, b.scale);
  const numerator = a.digits * 10n ** BigInt(scale - a.scale) * 10000n;
  const denominator = b.digits * 10n ** BigInt(scale - b.scale);
  const basisPoints = numerator / denominator;
  return Number(basisPoints > 10000n ? 10000n : basisPoints) / 100;
};

/** A ceiling window in local time. */
export const ceilingWindowText = (start: string, end: string): string => `${dateText(start)} to ${dateText(end)}`;

/** The lane line under a ceiling row's model name: account, billing class, native-agent mode, then the measure. */
export const ceilingLaneText = (target: AlertCeiling['target'], measure: string): string => [requestTargetScope(target), measure].filter(Boolean).join(' · ');

export function MoneyCeilingRow({ target, ceiling }: { readonly target: AlertCeiling['target']; readonly ceiling: AlertMoneyCeiling }) {
  const { rule, summary } = ceiling;
  const lower = summary?.valued_subtotal;
  const usage = lower === undefined ? undefined : percent(lower, rule.limit_amount);
  const reached = lower !== undefined && isFiniteMoneyDecimal(lower) && compareMoneyDecimals(lower, rule.limit_amount) >= 0;
  const state = !rule.enabled || usage === undefined || (summary !== undefined && !summary.complete && !reached)
    ? 'no-data' : reached ? 'failed' : usage >= 80 ? 'holding' : 'healthy';
  const used = summary ? `${summary.complete ? '' : 'at least '}${moneyText(summary.amount ?? summary.valued_subtotal, rule.currency)}` : 'no spend summary';
  const reason = ceiling.reason || (reached ? 'Reached; new work is stopped and held on the Board.' : summary ? STOP_AND_PARK : 'Estimated API cost unavailable.');
  // Requests the host could not price (no published price for the model) are named, never counted as free.
  const unpriced = summary && !summary.complete ? summary.gaps.filter((gap) => gap.reason.startsWith('valuation_')).reduce((n, gap) => n + gap.attempt_count, 0) : 0;
  const coverage = summary?.complete ? 'complete coverage' : unpriced > 0 ? `${unpriced} request${unpriced === 1 ? '' : 's'} could not be priced, so the amount may be low` : 'incomplete coverage';
  return <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor(state)} showWord={false} /><span><strong>{target.label || target.model}</strong><small>{ceilingLaneText(target, `${rule.currency} estimated API cost`)}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">estimated API cost / {rule.currency}</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">{rule.enabled ? withPeriod(moneyText(rule.limit_amount, rule.currency), rule.period) : 'disabled'}</span></span>
    <span className="alertsCeilings__used" role="cell">{usage === undefined || state === 'no-data' ? <span className="alertsCeilings__unknownValue">{used}</span> : <><span className={`alertsCeilings__track ${LANE_FILL[target.scope.intended_class] ?? ''}`} role="progressbar" aria-label={`${rule.currency} estimated API cost ceiling for ${target.label || target.model}`} aria-valuetext={`${used} of ${moneyText(rule.limit_amount, rule.currency)}${summary?.complete ? '' : ', lower bound'}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={usage}><span style={{ width: `${usage}%` }} /></span><span>{used}</span></>}</span>
    <span className="alertsCeilings__onHit" role="cell">{reason}<small>{summary ? `${ceilingWindowText(summary.window_start, summary.window_end)} · ${coverage}` : ceilingWindowText(rule.window_start, rule.window_end)}</small></span>
  </div>;
}

/** The lane's estimated-cost ceiling when the host could not project any money rule for it: the host's reason in place of a measurement. */
export function MoneyReasonRow({ target, reason }: { readonly target: AlertCeiling['target']; readonly reason: string }) {
  return <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor('unavailable')} showWord={false} /><span><strong>{target.label || target.model}</strong><small>{ceilingLaneText(target, 'Estimated API cost')}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">estimated API cost</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">not usable</span></span>
    <span className="alertsCeilings__used" role="cell"><span className="alertsCeilings__unknownValue">not measured</span></span>
    <span className="alertsCeilings__onHit" role="cell">{reason}</span>
  </div>;
}
