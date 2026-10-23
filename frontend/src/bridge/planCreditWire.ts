export type OllamaPlanCreditPlan = 'free' | 'pro' | 'max' | 'team' | 'custom';
export type PlanCreditCoverage = 'complete' | 'partial' | 'unavailable';
export type PlanCreditState = '' | 'normal' | 'warning' | 'over_credit';

export interface AccountPlanCreditPatch {
  readonly account_id: string;
  readonly plan: OllamaPlanCreditPlan | '';
  readonly billing_day?: number;
  readonly custom_amount?: string;
}

export interface PlanCreditProjection {
  readonly plan: Exclude<OllamaPlanCreditPlan, 'free'>;
  readonly billing_day?: number;
  readonly credit_amount: string;
  readonly period_start?: string;
  readonly period_end?: string;
  readonly reset_at?: string;
  /** Published-rate estimate subtotal. Empty means no valued subtotal exists. */
  readonly estimated_spend: string;
  readonly currency: 'USD';
  readonly attempt_count: number;
  readonly unpriced_attempts: number;
  readonly coverage: PlanCreditCoverage;
  readonly state: PlanCreditState;
  readonly reason?: string;
}

export interface UsagePlanCredit {
  readonly account_id: string;
  readonly plan_credit: PlanCreditProjection;
}

type Row = Record<string, unknown>;
const object = (value: unknown, label: string): Row => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Row;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (typeof value !== 'number' || !Number.isSafeInteger(value) || value < 0) throw new Error(`Malformed ${label}.`);
  return value;
};
const optionalDate = (row: Row, key: string): string | undefined => {
  if (row[key] === undefined || row[key] === null) return undefined;
  const value = text(row[key], key);
  if (!Number.isFinite(Date.parse(value))) throw new Error(`Malformed ${key}.`);
  return value;
};

export function parsePlanCreditProjection(value: unknown, label = 'plan_credit'): PlanCreditProjection {
  const row = object(value, label);
  const plan = text(row.plan, `${label}.plan`);
  if (!['pro', 'max', 'team', 'custom'].includes(plan)) throw new Error(`Malformed ${label}.plan.`);
  const billingDay = row.billing_day === undefined || row.billing_day === null ? undefined : integer(row.billing_day, `${label}.billing_day`);
  if (billingDay !== undefined && (billingDay < 1 || billingDay > 31)) throw new Error(`Malformed ${label}.billing_day.`);
  const coverage = text(row.coverage, `${label}.coverage`);
  if (!['complete', 'partial', 'unavailable'].includes(coverage)) throw new Error(`Malformed ${label}.coverage.`);
  const state = text(row.state, `${label}.state`);
  if (!['', 'normal', 'warning', 'over_credit'].includes(state)) throw new Error(`Malformed ${label}.state.`);
  if (row.currency !== 'USD') throw new Error(`Malformed ${label}.currency.`);
  return {
    plan: plan as PlanCreditProjection['plan'],
    ...(billingDay === undefined ? {} : { billing_day: billingDay }),
    credit_amount: text(row.credit_amount, `${label}.credit_amount`),
    ...(optionalDate(row, 'period_start') === undefined ? {} : { period_start: optionalDate(row, 'period_start') }),
    ...(optionalDate(row, 'period_end') === undefined ? {} : { period_end: optionalDate(row, 'period_end') }),
    ...(optionalDate(row, 'reset_at') === undefined ? {} : { reset_at: optionalDate(row, 'reset_at') }),
    estimated_spend: text(row.estimated_spend, `${label}.estimated_spend`), currency: 'USD',
    attempt_count: integer(row.attempt_count, `${label}.attempt_count`),
    unpriced_attempts: integer(row.unpriced_attempts, `${label}.unpriced_attempts`),
    coverage: coverage as PlanCreditCoverage, state: state as PlanCreditState,
    ...(row.reason === undefined ? {} : { reason: text(row.reason, `${label}.reason`) }),
  };
}

export function parseUsagePlanCredit(value: unknown, index: number): UsagePlanCredit {
  const label = `usage.plan_credits[${index}]`;
  const row = object(value, label);
  return { account_id: text(row.account_id, `${label}.account_id`), plan_credit: parsePlanCreditProjection(row.plan_credit, `${label}.plan_credit`) };
}
