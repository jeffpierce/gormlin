import type { MoneyLimitRule, RequestLimitScope } from './requestPolicyWire';
import { isFiniteMoneyDecimal } from './moneyDecimal';

// Config rows are read by the config view (requestPolicyRequests.ts), which is
// not yet on the generated wire layer, so its money rule keeps this parser.
type Obj = Record<string, unknown>;
const obj = (value: unknown, label: string): Obj => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const scope = (value: unknown, label: string): RequestLimitScope => {
  const row = obj(value, label);
  return {
    account_id: text(row.account_id, `${label}.account_id`), route_instance_id: text(row.route_instance_id, `${label}.route_instance_id`),
    billing_lane_id: text(row.billing_lane_id, `${label}.billing_lane_id`), intended_class: text(row.intended_class, `${label}.intended_class`),
    ...(row.model_binding_id === undefined ? {} : { model_binding_id: text(row.model_binding_id, `${label}.model_binding_id`) }),
    ...(row.vendor_model_id === undefined ? {} : { vendor_model_id: text(row.vendor_model_id, `${label}.vendor_model_id`) }),
    ...(row.execution_mode === undefined ? {} : { execution_mode: text(row.execution_mode, `${label}.execution_mode`) }),
  };
};
const utc = (value: unknown, label: string): string => {
  const result = text(value, label);
  if (!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/.test(result) || !Number.isFinite(Date.parse(result))) throw new Error(`Malformed ${label}; expected UTC.`);
  return result;
};
export const parseMoneyLimitRule = (value: unknown, label = 'money.rule'): MoneyLimitRule => {
  const row = obj(value, label), amount = text(row.limit_amount, `${label}.limit_amount`);
  const currency = text(row.currency, `${label}.currency`), enabled = row.enabled;
  if (!isFiniteMoneyDecimal(amount) || typeof enabled !== 'boolean' || !/^[A-Z]{3}$/.test(currency)) throw new Error(`Malformed ${label} amount, currency, or enabled state.`);
  const start = utc(row.window_start, `${label}.window_start`), end = utc(row.window_end, `${label}.window_end`);
  if (Date.parse(end) <= Date.parse(start)) throw new Error(`Malformed ${label} window.`);
  return { policy_id: text(row.policy_id, `${label}.policy_id`), scope: scope(row.scope, `${label}.scope`), enabled,
    limit_amount: amount, currency, window_start: start, window_end: end,
    ...(row.inactive_reason === undefined ? {} : { inactive_reason: text(row.inactive_reason, `${label}.inactive_reason`) }) };
};
