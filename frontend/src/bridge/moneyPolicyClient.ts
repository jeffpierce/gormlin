import { SchemaMoneyPolicySummary } from './generated/moneyPolicy.gen';
import type { MoneyPolicyQuery, MoneyPolicySummary, RequestLimitScope } from './generated/moneyPolicy.gen';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;

const UTC = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z$/;
export const moneyScopeKey = (value: RequestLimitScope) => JSON.stringify([value.account_id, value.route_instance_id, value.model_binding_id ?? '', value.vendor_model_id ?? '', value.execution_mode ?? '', value.billing_lane_id, value.intended_class]);

// The window a reply measured must be the requested one; for a recurring rule
// (a request with a period) the host answers the current period, which lies
// inside the requested window and carries the same period.
const answersWindow = (payload: MoneyPolicyQuery, reply: MoneyPolicySummary, start: number, end: number): boolean => {
  const from = Date.parse(reply.window_start), to = Date.parse(reply.window_end);
  if (!payload.period) return !reply.period && from === start && to === end;
  return reply.period === payload.period && Number.isFinite(from) && Number.isFinite(to) && from >= start && to <= end && to > from;
};

// Replies come from Gormlin's own host and are typed by the generated wire
// layer (go run ./tools/wiregen), so their shape is not re-validated here. The
// request needs an explicit UTC window and the reply must answer that scope.
export async function moneyPolicySummaryRequest(request: Request, payload: MoneyPolicyQuery): Promise<MoneyPolicySummary> {
  const start = Date.parse(payload.window_start), end = Date.parse(payload.window_end);
  if (!UTC.test(payload.window_start) || !UTC.test(payload.window_end) || !Number.isFinite(start) || !Number.isFinite(end) || end <= start || !/^[A-Z]{3}$/.test(payload.currency)) throw new Error('The estimated-money summary needs an explicit UTC window and currency.');
  const reply = (await request('query', SchemaMoneyPolicySummary, { ...payload }, [SchemaMoneyPolicySummary], 30_000)) as MoneyPolicySummary;
  if (moneyScopeKey(reply.scope) !== moneyScopeKey(payload.scope) || !answersWindow(payload, reply, start, end) || reply.currency !== payload.currency) throw new Error('The estimated-money summary does not match the requested scope, currency, or UTC window.');
  return reply;
}
