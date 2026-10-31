import { Schema } from '../bridge/schemaNames';
import type { UsageHistoryClient, UsageHistoryDay, UsageHistoryDays, UsageHistoryReply, UsageSessionBudget } from './usageHistoryWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], timeout?: number) => Promise<unknown>;
type Row = Record<string, unknown>;

function row(value: unknown, label: string): Row {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed usage history ${label}.`);
  return value as Row;
}
const text = (value: unknown, label: string): string => { if (typeof value !== 'string') throw new Error(`Malformed usage history ${label}.`); return value; };
const count = (value: unknown, label: string): number => { if (!Number.isSafeInteger(value) || (value as number) < 0) throw new Error(`Malformed usage history ${label}.`); return value as number; };
const list = (value: unknown, label: string): readonly unknown[] => { if (!Array.isArray(value)) throw new Error(`Malformed usage history ${label}.`); return value; };

function day(value: unknown, i: number): UsageHistoryDay {
  const r = row(value, `points[${i}]`);
  const cost: Record<string, string> = {};
  for (const [currency, amount] of Object.entries(row(r.cost, `points[${i}].cost`))) cost[currency] = text(amount, `points[${i}].cost.${currency}`);
  return { date: text(r.date, 'date'), requests: count(r.requests, 'requests'), input_tokens: count(r.input_tokens, 'input_tokens'), output_tokens: count(r.output_tokens, 'output_tokens'), cost };
}
function session(value: unknown, i: number): UsageSessionBudget {
  const r = row(value, `sessions[${i}]`);
  return { conversation_id: text(r.conversation_id, 'conversation_id'), tokens: count(r.tokens, 'tokens'), percent: count(r.percent, 'percent') };
}

export function parseUsageHistory(value: unknown, days: UsageHistoryDays): UsageHistoryReply {
  const r = row(value, 'reply');
  if (r.days !== days) throw new Error(`Usage history answered ${String(r.days)} days, not the ${days} asked.`);
  const points = list(r.points, 'points').map(day);
  if (points.length !== days) throw new Error(`Usage history returned ${points.length} days, not ${days}.`);
  return {
    as_of: text(r.as_of, 'as_of'), days, from: text(r.from, 'from'), to: text(r.to, 'to'), timezone: text(r.timezone, 'timezone'),
    points, currencies: list(r.currencies, 'currencies').map((c) => text(c, 'currency')),
    requests: count(r.requests, 'requests'), unpriced_requests: count(r.unpriced_requests, 'unpriced_requests'),
    budget_tokens: count(r.budget_tokens, 'budget_tokens'), sessions: list(r.sessions, 'sessions').map(session), sessions_total: count(r.sessions_total, 'sessions_total'),
  };
}

export function usageHistoryRequests(request: Request): UsageHistoryClient {
  return {
    async usageHistory(days: UsageHistoryDays): Promise<UsageHistoryReply> {
      return parseUsageHistory(await request('query', Schema.UsageHistory, { days }, [Schema.UsageHistory], 30_000), days);
    },
  };
}
