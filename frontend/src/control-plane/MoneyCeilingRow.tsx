import type { AlertMoneyCeiling, AlertCeiling } from '../bridge/generated/alerts.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyPolicyWire';
import { StatusIndicator } from '../primitives/status-indicator/StatusIndicator';
import { stateFor } from '../state-vocab';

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

export function MoneyCeilingRow({ target, ceiling }: { readonly target: AlertCeiling['target']; readonly ceiling: AlertMoneyCeiling }) {
  const { rule, summary } = ceiling;
  const lower = summary?.valued_subtotal;
  const usage = lower === undefined ? undefined : percent(lower, rule.limit_amount);
  const reached = lower !== undefined && isFiniteMoneyDecimal(lower) && compareMoneyDecimals(lower, rule.limit_amount) >= 0;
  const state = !rule.enabled || usage === undefined || (summary !== undefined && !summary.complete && !reached)
    ? 'no-data' : reached ? 'failed' : usage >= 80 ? 'holding' : 'healthy';
  const used = summary ? `${summary.complete ? '' : 'at least '}${summary.amount ?? summary.valued_subtotal} ${rule.currency}` : 'no spend summary';
  const reason = ceiling.reason || (summary ? reached ? 'Reached; new work is stopped and held on the Board.' : summary.complete ? 'Accumulated estimated API cost.' : 'Coverage is incomplete; this is a lower bound.' : 'Estimated API cost unavailable.');
  return <div className="alertsCeilings__ceilingRow" role="row">
    <span className="alertsCeilings__lane" role="rowheader"><StatusIndicator className="alertsCeilings__laneMark" state={stateFor(state)} showWord={false} /><span><strong>{target.label || target.model}</strong><small>{target.account_label} · {target.scope.intended_class || 'billing class not reported'} · {rule.currency} estimated API cost · {target.execution_mode}</small></span></span>
    <span className="alertsCeilings__unit" role="cell">estimated API cost / {rule.currency}</span>
    <span className="alertsCeilings__limitCell" role="cell"><span className="alertsCeilings__limit">{rule.enabled ? `${rule.limit_amount} ${rule.currency}` : 'disabled'}</span></span>
    <span className="alertsCeilings__used" role="cell">{usage === undefined || state === 'no-data' ? <span className="alertsCeilings__unknownValue">{used}</span> : <><span className="alertsCeilings__track" role="progressbar" aria-label={`${rule.currency} estimated API cost ceiling for ${target.label || target.model}`} aria-valuetext={`${used} of ${rule.limit_amount} ${rule.currency}${summary?.complete ? '' : ', lower bound'}`} aria-valuemin={0} aria-valuemax={100} aria-valuenow={usage}><span style={{ width: `${usage}%` }} /></span><span>{used}</span></>}</span>
    <span className="alertsCeilings__onHit" role="cell">{reason}<small>{summary ? `UTC ${summary.window_start} to ${summary.window_end} · ${summary.complete ? 'complete coverage' : 'incomplete coverage'}` : `${rule.window_start} to ${rule.window_end}`}</small></span>
  </div>;
}
