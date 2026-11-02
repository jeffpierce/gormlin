import type { PlanCreditProjection } from '../bridge/generated/providers.gen';
import { isFiniteMoneyDecimal } from '../bridge/moneyPolicyWire';
import { OLLAMA_RATE_PROVENANCE } from './usageOllamaProvenance';

const planNames: Record<PlanCreditProjection['plan'], string> = { free: 'Free', pro: 'Pro', max: 'Max', team: 'Team', custom: 'Custom' };
export const planCreditMoneyText = (value: string): string => {
  if (!isFiniteMoneyDecimal(value)) return 'not reported';
  const [wholeText, fraction = ''] = value.split('.');
  let whole = BigInt(wholeText);
  let cents = BigInt((fraction + '00').slice(0, 2));
  if (fraction[2] !== undefined && fraction[2] >= '5') cents++;
  whole += cents / 100n;
  cents %= 100n;
  return `$${whole}${/[1-9]/.test(fraction) ? `.${cents.toString().padStart(2, '0')}` : ''}`;
};

export function planCreditPercent(used: string, credit: string): number | undefined {
  if (!isFiniteMoneyDecimal(used) || !isFiniteMoneyDecimal(credit)) return undefined;
  const parts = (raw: string) => {
    const [whole, fraction = ''] = raw.split('.');
    return { digits: BigInt(`${whole}${fraction}`), scale: fraction.length };
  };
  const a = parts(used), b = parts(credit), scale = Math.max(a.scale, b.scale);
  const usedUnits = a.digits * 10n ** BigInt(scale - a.scale);
  const creditUnits = b.digits * 10n ** BigInt(scale - b.scale);
  if (creditUnits === 0n) return undefined;
  return Number((usedUnits * 100n + creditUnits / 2n) / creditUnits);
}

const reasonText: Record<string, string> = {
  billing_day_not_set: 'Billing day not set; period estimate unavailable.',
  period_estimate_unavailable: 'Period estimate unavailable.',
  period_usage_unavailable: 'Usage history could not be read for this period.',
  published_pricing_authority_unavailable: 'Published Ollama pricing is unavailable.',
  captured_attempt_valuation_unavailable: 'Captured usage pricing is unavailable.',
  full_window_usage_reader_unavailable: 'Full period usage history is unavailable.',
  full_window_attempts_unavailable: 'Full period usage history could not be read.',
  full_window_pricing_unavailable: 'Some usage could not be priced.',
  duplicate_full_window_valuation: 'Usage pricing could not be combined for this period.',
  no_priced_attempts: 'No usage attempts could be priced for this period.',
  plan_credit_configuration_unavailable: 'Ollama plan credit settings could not be read.',
};

export function planCreditReasonText(reason: string | undefined): string {
  return reasonText[reason ?? ''] ?? 'The plan credit estimate is unavailable.';
}

export function planCreditPeriodLine(projection: PlanCreditProjection): string {
  if (projection.billing_day === undefined) return `Ollama ${planNames[projection.plan]} · billing day not set · period unavailable · ${OLLAMA_RATE_PROVENANCE}`;
  if (!projection.period_start || !projection.period_end) return `Ollama ${planNames[projection.plan]} · period estimate unavailable · ${OLLAMA_RATE_PROVENANCE}`;
  const spend = isFiniteMoneyDecimal(projection.estimated_spend)
    ? `${projection.coverage === 'partial' ? 'at least ' : ''}${planCreditMoneyText(projection.estimated_spend)} of ${planCreditMoneyText(projection.credit_amount)} this period`
    : 'estimated spend unavailable this period';
  return `Ollama ${planNames[projection.plan]} · ${spend} · ${OLLAMA_RATE_PROVENANCE}`;
}
