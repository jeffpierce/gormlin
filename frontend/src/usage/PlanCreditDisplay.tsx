import type { PlanCreditProjection } from '../bridge/generated/usage.gen';
import { compareMoneyDecimals, isFiniteMoneyDecimal } from '../bridge/moneyDecimal';
import { Progress } from '../primitives/progress/Progress';
import { costGapText } from './costGapText';
import { OLLAMA_RATE_PROVENANCE } from './usageOllamaProvenance';
import { planCreditMoneyText, planCreditPercent, planCreditReasonText } from './planCreditText';
import './planCredit.css';

const planLabel: Record<PlanCreditProjection['plan'], string> = {
  free: 'Free', pro: 'Pro', max: 'Max', team: 'Team', custom: 'Custom',
};

function subtractMoney(left: string, right: string): string {
  const parts = (value: string) => { const [whole, fraction = ''] = value.split('.'); return { whole, fraction }; };
  const a = parts(left), b = parts(right), scale = Math.max(a.fraction.length, b.fraction.length);
  const factor = 10n ** BigInt(scale);
  const value = (part: ReturnType<typeof parts>) => BigInt(part.whole) * factor + BigInt((part.fraction + '0'.repeat(scale - part.fraction.length)) || '0');
  const cents = value(a) - value(b), digits = cents.toString().padStart(scale + 1, '0');
  if (scale === 0) return digits;
  return `${digits.slice(0, -scale)}.${digits.slice(-scale).replace(/0+$/, '') || '0'}`;
}

function resetDate(value: string | undefined): string | undefined {
  if (!value || !Number.isFinite(Date.parse(value))) return undefined;
  return new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', timeZone: 'UTC' }).format(new Date(value));
}

function progressValues(projection: PlanCreditProjection): { completed: number; total: number } | undefined {
  const { estimated_spend: spend, credit_amount: credit } = projection;
  if (!isFiniteMoneyDecimal(spend) || !isFiniteMoneyDecimal(credit) || Number(credit) <= 0) return undefined;
  const spendValue = Number(spend), creditValue = Number(credit);
  if (!Number.isFinite(spendValue) || !Number.isFinite(creditValue)) return undefined;
  return { completed: Math.min(spendValue, creditValue), total: creditValue };
}

export function PlanCreditDisplay({ projection, className = '', context = 'account' }: {
  readonly projection: PlanCreditProjection;
  readonly className?: string;
  readonly context?: 'account' | 'usage';
}) {
  const periodAvailable = projection.billing_day !== undefined && Boolean(projection.period_start && projection.period_end);
  const progress = periodAvailable ? progressValues(projection) : undefined;
  const warning = periodAvailable && (projection.state === 'warning' || projection.state === 'over_credit');
  const over = periodAvailable && projection.state === 'over_credit'
    && isFiniteMoneyDecimal(projection.estimated_spend)
    && isFiniteMoneyDecimal(projection.credit_amount)
    && compareMoneyDecimals(projection.estimated_spend, projection.credit_amount) >= 0;
  const overage = over
    ? subtractMoney(projection.estimated_spend, projection.credit_amount)
    : undefined;
  const warningPercent = planCreditPercent(projection.estimated_spend, projection.credit_amount);
  const reset = resetDate(projection.reset_at);
  const spendText = !periodAvailable
    ? projection.billing_day === undefined ? 'Billing day not set · period unavailable' : 'Period estimate unavailable'
    : isFiniteMoneyDecimal(projection.estimated_spend)
      ? `${projection.coverage === 'partial' ? 'At least ' : ''}${planCreditMoneyText(projection.estimated_spend)} estimated of ${planCreditMoneyText(projection.credit_amount)} ${context === 'usage' ? 'plan credit this period' : 'credit used'}`
      : `Estimated spend unavailable of ${planCreditMoneyText(projection.credit_amount)} ${context === 'usage' ? 'plan credit this period' : 'credit'}`;
  const resetText = reset ? ` · resets ${reset}` : periodAvailable ? ' · reset date unavailable' : '';
  const classNames = ['planCredit', warning ? 'planCredit--warning' : '', className].filter(Boolean).join(' ');

  return <div className={classNames}>
    <div className="planCredit__line">
      <strong>{planLabel[projection.plan]} plan</strong>
      <span>{spendText}{resetText}</span>
      {warning && <strong className="planCredit__warning">{overage === undefined ? `Warning · ${planCreditMoneyText(projection.estimated_spend)} estimated of ${planCreditMoneyText(projection.credit_amount)} · ${warningPercent ?? 'not reported'}%` : 'Warning'}</strong>}
    </div>
    {overage !== undefined && <p className="planCredit__overage">Over plan credit by ${overage} · billed at the same rates</p>}
    {progress && <Progress className="planCredit__progress"
      fact={{ kind: 'measured', completed: progress.completed, total: progress.total, unit: 'estimated USD' }}
      aria-label={`${planLabel[projection.plan]} plan credit used, estimated from Ollama's published rates`} />}
    <p className="planCredit__provenance">{OLLAMA_RATE_PROVENANCE}{projection.coverage !== 'complete' ? ` · ${projection.coverage} coverage` : ''}</p>
    {projection.unpriced_attempts > 0 && <p className="planCredit__coverage">{projection.unpriced_attempts} attempt{projection.unpriced_attempts === 1 ? '' : 's'} not counted in full: {costGapText(projection.unpriced_reasons) || 'the reason is not known'}.</p>}
    {projection.coverage === 'unavailable' && <p className="planCredit__coverage">{planCreditReasonText(projection.reason)}</p>}
  </div>;
}
