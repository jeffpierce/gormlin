import { Schema } from './schemas';
import { parseRequestLimitScope, parseRequestLimitRule, parseRequestPolicySummary, parseTimeLimitRule, parseTimePolicySummary } from './requestPolicyRequests';
import { moneyScopeKey, parseMoneyLimitRule, parseMoneyPolicySummary } from './moneyPolicyWire';
import type { AlertEvent, AlertDeliveryReceipt, AlertCeiling, AlertBadge, AlertApplyReceipt, AlertChannel, AlertEventKind, AlertsClient, AlertsView } from './alertsWire';
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;
const obj = (v: unknown, label: string): Obj => { if (typeof v !== 'object' || v === null || Array.isArray(v)) throw new Error(`Malformed ${label}.`); return v as Obj; };
const text = (v: unknown, label: string): string => { if (typeof v !== 'string') throw new Error(`Malformed ${label}.`); return v; };
const integer = (v: unknown, label: string): number => { if (!Number.isSafeInteger(v)) throw new Error(`Malformed ${label}.`); return v as number; };
const parseBadge = (value: unknown): AlertBadge | undefined => {
  if (value === undefined) return undefined;
  const r = obj(value, 'alerts.badge'), count = integer(r.waiting_count, 'badge.waiting_count');
  if (count < 0 || typeof r.observed !== 'boolean' || typeof r.ceiling_stopped !== 'boolean') throw new Error('Malformed badge observation.');
  return { waiting_count: count, observed: r.observed, ceiling_stopped: r.ceiling_stopped,
    ...(r.reason === undefined ? {} : { reason: text(r.reason, 'badge.reason') }) };
};
const kinds: readonly AlertEventKind[] = ['dag:task_holding', 'tokens:ceiling_reached', 'dag:task_failed', 'dag:completed', 'dag:parked', 'roster:frame', 'tokens:summary', 'tokens:budget', 'agent:notify'];
const channelNames: readonly AlertChannel[] = ['in_app', 'badge', 'os_toast', 'discord'];
const choice = <T extends string>(value: unknown, choices: readonly T[], label: string): T => {
  if (typeof value !== 'string' || !choices.includes(value as T)) throw new Error(`Malformed ${label}.`);
  return value as T;
};
const boolean = (value: unknown, label: string): boolean => { if (typeof value !== 'boolean') throw new Error(`Malformed ${label}.`); return value; };
const optionalText = (value: unknown, label: string): string | undefined => value === undefined ? undefined : text(value, label);
const parseDiscordReceipt = (value: unknown): AlertDeliveryReceipt | undefined => {
  if (value === undefined) return undefined;
  const r = obj(value, 'event.discord_delivery');
  const state = choice(r.state, ['pending', 'sending', 'delivered', 'failed', 'interrupted', 'skipped_startup', 'skipped_disabled'] as const, 'Discord delivery state');
  return { state, observed_at: optionalText(r.observed_at, 'Discord delivery time'), reason: optionalText(r.reason, 'Discord delivery reason') };
};
const parseEvent = (value: unknown): AlertEvent => {
  const r = obj(value, 'alert.event');
  const id = text(r.id, 'event.id');
  if (!id) throw new Error('Malformed event identity.');
  const holdId = optionalText(r.hold_id, 'event.hold_id');
  const holdGeneration = r.hold_generation === undefined ? undefined : integer(r.hold_generation, 'event.hold_generation');
  if (Boolean(holdId) !== (holdGeneration !== undefined) || (holdGeneration !== undefined && holdGeneration <= 0)) throw new Error('Malformed alert hold target.');
  const policyParkId = optionalText(r.policy_park_id, 'event.policy_park_id'), operationId = optionalText(r.operation_id, 'event.operation_id'), conversationId = optionalText(r.conversation_id, 'event.conversation_id');
  const hasParkTarget = [policyParkId, operationId, conversationId].some((part) => part !== undefined);
  if (hasParkTarget && ![policyParkId, operationId, conversationId].every((part) => typeof part === 'string' && part.length > 0)) throw new Error('Malformed alert policy park target.');
  if (id.startsWith('policy-park:') !== Boolean(policyParkId) || (policyParkId && (id !== `policy-park:${policyParkId}` || r.event_kind !== 'tokens:ceiling_reached'))) throw new Error('Inconsistent alert policy park identity.');
  return { id, hold_id: holdId, hold_generation: holdGeneration, policy_park_id: policyParkId, operation_id: operationId, conversation_id: conversationId, event_kind: choice(r.event_kind, kinds, 'event.kind'), source: text(r.source, 'event.source'),
    run_id: optionalText(r.run_id, 'event.run_id'), task_id: optionalText(r.task_id, 'event.task_id'),
    attempt_id: optionalText(r.attempt_id, 'event.attempt_id'), reason: optionalText(r.reason, 'event.reason'),
    observed_at: text(r.observed_at, 'event.observed_at'), discord_delivery: parseDiscordReceipt(r.discord_delivery) };
};
const parseActivation = (value: unknown): AlertsView['activation'] => {
  if (value === undefined) return undefined;
  const r = obj(value, 'alerts.activation');
  const policyParkId = optionalText(r.policy_park_id, 'activation.policy_park_id'), operationId = optionalText(r.operation_id, 'activation.operation_id'), conversationId = optionalText(r.conversation_id, 'activation.conversation_id');
  const hasParkTarget = [policyParkId, operationId, conversationId].some((part) => part !== undefined);
  if (hasParkTarget && ![policyParkId, operationId, conversationId].every((part) => typeof part === 'string' && part.length > 0)) throw new Error('Malformed activation policy park target.');
  if (text(r.event_id, 'activation.event_id').startsWith('policy-park:') !== Boolean(policyParkId) || (policyParkId && (r.event_id !== `policy-park:${policyParkId}` || r.event_kind !== 'tokens:ceiling_reached'))) throw new Error('Inconsistent activation policy park identity.');
  return { sequence: integer(r.sequence, 'activation.sequence'), event_id: text(r.event_id, 'activation.event_id'), event_kind: r.event_kind === undefined ? undefined : choice(r.event_kind, kinds, 'activation.event_kind'), hold_id: optionalText(r.hold_id, 'activation.hold_id'), hold_generation: r.hold_generation === undefined ? undefined : integer(r.hold_generation, 'activation.hold_generation'), current_hold_generation: r.current_hold_generation === undefined ? undefined : integer(r.current_hold_generation, 'activation.current_hold_generation'), hold_state: optionalText(r.hold_state, 'activation.hold_state'), run_id: optionalText(r.run_id, 'activation.run_id'), task_id: optionalText(r.task_id, 'activation.task_id'), attempt_id: optionalText(r.attempt_id, 'activation.attempt_id'), policy_park_id: policyParkId, operation_id: operationId, conversation_id: conversationId, target: choice(r.target, ['available', 'settled', 'replaced', 'unavailable'] as const, 'activation.target'), reason: optionalText(r.reason, 'activation.reason'), received_at: text(r.received_at, 'activation.received_at'), window_focus: text(r.window_focus, 'activation.window_focus') };
};
const parseCeiling = (value: unknown): AlertCeiling => {
  const r = obj(value, 'alert.ceiling'), b = obj(r.target, 'ceiling.target');
  if (typeof b.current_observed !== 'boolean') throw new Error('Malformed ceiling target observation.');
  const target = { scope: parseRequestLimitScope(b.scope, 'target.scope'), label: text(b.label, 'target.label'),
    account_label: text(b.account_label, 'target.account_label'), model: text(b.model, 'target.model'), execution_mode: text(b.execution_mode, 'target.execution_mode'), current_observed: b.current_observed };
  const rule = r.rule === undefined ? undefined : parseRequestLimitRule(r.rule, 'ceiling.rule');
  const summary = r.summary === undefined ? undefined : parseRequestPolicySummary(r.summary);
  const timeRule = r.time_rule === undefined ? undefined : parseTimeLimitRule(r.time_rule, 'ceiling.time_rule');
  const timeSummary = r.time_summary === undefined ? undefined : parseTimePolicySummary(r.time_summary);
  const moneyRule = r.money_rule === undefined ? undefined : parseMoneyLimitRule(r.money_rule, 'ceiling.money_rule');
  const moneySummary = r.money_summary === undefined ? undefined : parseMoneyPolicySummary(r.money_summary);
  if (r.money_ceilings !== undefined && !Array.isArray(r.money_ceilings)) throw new Error('Malformed money ceilings.');
  const moneyCeilings = (Array.isArray(r.money_ceilings) ? r.money_ceilings : []).map((value, index) => {
    const row = obj(value, `ceiling.money_ceilings[${index}]`), money = parseMoneyLimitRule(row.rule, `ceiling.money_ceilings[${index}].rule`);
    const summary = row.summary === undefined ? undefined : parseMoneyPolicySummary(row.summary);
    if (summary && (moneyScopeKey(money.scope) !== moneyScopeKey(summary.scope) || money.currency !== summary.currency || Date.parse(money.window_start) !== Date.parse(summary.window_start) || Date.parse(money.window_end) !== Date.parse(summary.window_end))) throw new Error('Money ceiling measurement does not match its exact rule.');
    return { rule: money, summary, reason: optionalText(row.reason, `ceiling.money_ceilings[${index}].reason`) };
  });
  for (const related of [rule, summary, timeRule, timeSummary, moneyRule, moneySummary]) {
    if (related && Object.entries(target.scope).some(([key, field]) => related.scope[key as keyof typeof target.scope] !== field)) throw new Error('Ceiling evidence belongs to a different route and model.');
  }
  if (rule && summary && (Date.parse(rule.window_start) !== Date.parse(summary.window_start) || Date.parse(rule.window_end) !== Date.parse(summary.window_end))) throw new Error('Ceiling usage belongs to a different window.');
  if (timeRule && timeSummary && (Date.parse(timeRule.window_start) !== Date.parse(timeSummary.window_start) || Date.parse(timeRule.window_end) !== Date.parse(timeSummary.window_end))) throw new Error('Elapsed-time usage belongs to a different window.');
  for (const ceiling of moneyCeilings) if (Object.entries(target.scope).some(([key, field]) => ceiling.rule.scope[key as keyof typeof target.scope] !== field)) throw new Error('Money ceiling belongs to a different route and model.');
  if (moneyRule && moneySummary && (moneyRule.currency !== moneySummary.currency || Date.parse(moneyRule.window_start) !== Date.parse(moneySummary.window_start) || Date.parse(moneyRule.window_end) !== Date.parse(moneySummary.window_end))) throw new Error('Money usage belongs to a different currency or window.');
  return { target, rule, summary, time_rule: timeRule, time_summary: timeSummary, money_ceilings: moneyCeilings,
    money_rule: moneyRule, money_summary: moneySummary, money_reason: optionalText(r.money_reason, 'ceiling.money_reason'),
    time_reason: optionalText(r.time_reason, 'ceiling.time_reason'), reason: optionalText(r.reason, 'ceiling.reason') };
};
const parseView = (value: unknown): AlertsView => {
  const r = obj(value, 'alerts');
  if (!Array.isArray(r.preferences) || !Array.isArray(r.channels) || !Array.isArray(r.events) || !Array.isArray(r.ceilings)) throw new Error('Malformed alerts collections.');
  const revision = integer(r.revision, 'alerts.revision');
  if (revision < 0) throw new Error('Malformed alerts revision.');
  return { revision, badge: parseBadge(r.badge), activation: parseActivation(r.activation),
    preferences: r.preferences.map((value) => { const p = obj(value, 'preference'); return { event_kind: choice(p.event_kind, kinds, 'preference.event'), channel: choice(p.channel, channelNames, 'preference.channel'), enabled: boolean(p.enabled, 'preference.enabled') }; }),
    channels: r.channels.map((value) => { const c = obj(value, 'channel'); return { channel: choice(c.channel, channelNames, 'channel.name'), supported: boolean(c.supported, 'channel.supported'), reason: text(c.reason, 'channel.reason') }; }),
    events: r.events.map(parseEvent), ceilings: r.ceilings.map(parseCeiling), as_of: text(r.as_of, 'alerts.as_of'),
    completeness: text(r.completeness, 'alerts.completeness'), reason: optionalText(r.reason, 'alerts.reason') };
};
const parseReceipt = (v: unknown): AlertApplyReceipt => { const r=obj(v,'alerts.apply'); return {expected_revision:integer(r.expected_revision,'receipt.expected_revision'),resulting_revision:integer(r.resulting_revision,'receipt.resulting_revision'),outcome:text(r.outcome,'receipt.outcome'),message:text(r.message,'receipt.message')}; };
export function alertsRequests(request: Request): AlertsClient { return {
  async readAlerts() { return parseView(await request('query',Schema.AlertsRead,{},[Schema.AlertsRead],30_000)); },
  async applyAlertPreference(payload: { readonly expected_revision:number; readonly event_kind:AlertEventKind; readonly channel:AlertChannel; readonly enabled:boolean }) { return parseReceipt(await request('command',Schema.AlertsApply,payload as unknown as Record<string,unknown>,[Schema.AlertsApply],30_000)); },
}; }
