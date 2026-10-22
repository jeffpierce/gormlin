import { Schema } from './schemas';
import { parseRequestLimitRule, parseRequestLimitScope, parseTimeLimitRule } from './requestPolicyRequests';
import { moneyScopeKey, parseMoneyLimitRule, parseMoneyPolicySummary } from './moneyPolicyWire';
import type { PolicyMoneyDecision, PolicyParkAction, PolicyParkPage, PolicyParkRulingReceipt, PolicyParkRuleCommand, PolicyParkView, PolicyTimeLimitRule } from './policyParkWire';
type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;
const obj = (value: unknown, label: string): Obj => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) throw new Error(`Malformed ${label}.`);
  return value as Obj;
};
const text = (value: unknown, label: string): string => {
  if (typeof value !== 'string') throw new Error(`Malformed ${label}.`);
  return value;
};
const integer = (value: unknown, label: string): number => {
  if (!Number.isSafeInteger(value) || Number(value) < 0) throw new Error(`Malformed ${label}.`);
  return Number(value);
};
const timeRule = (value: unknown, label: string): PolicyTimeLimitRule => {
  const row = obj(value, label);
  const start = text(row.window_start, `${label}.window_start`), end = text(row.window_end, `${label}.window_end`);
  if (!Number.isFinite(Date.parse(start)) || !Number.isFinite(Date.parse(end)) || Date.parse(end) <= Date.parse(start)) throw new Error(`Malformed ${label} UTC window.`);
  return { ...parseTimeLimitRule(value, label), window_start: start, window_end: end };
};
const decision = <T>(value: unknown, label: string, parseRule: (value: unknown, label: string) => T) => {
  const row = obj(value, label);
  const revision = row.config_revision;
  if (!(typeof revision === 'string' && /^\d+$/.test(revision)) && !Number.isSafeInteger(revision)) throw new Error(`Malformed ${label}.config_revision.`);
  const summary = row.summary === undefined ? undefined : obj(row.summary, `${label}.summary`);
  return { policy_id: text(row.policy_id, `${label}.policy_id`), config_revision: typeof revision === 'string' ? revision : Number(revision),
    outcome: text(row.outcome, `${label}.outcome`),
    ...(row.occupied_before === undefined ? {} : { occupied_before: integer(row.occupied_before, `${label}.occupied_before`) }),
    ...(summary?.elapsed_milliseconds === undefined ? {} : { elapsed_milliseconds: integer(summary.elapsed_milliseconds, `${label}.summary.elapsed_milliseconds`) }),
    ...(row.rule === undefined ? {} : { rule: parseRule(row.rule, `${label}.rule`) }) };
};
const moneyDecision = (value: unknown, label: string): PolicyMoneyDecision => {
  const row = obj(value, label), revision = row.config_revision;
  if (!(typeof revision === 'string' && /^\d+$/.test(revision)) && !Number.isSafeInteger(revision)) throw new Error(`Malformed ${label}.config_revision.`);
  const rule = row.rule === undefined ? undefined : parseMoneyLimitRule(row.rule, `${label}.rule`);
  const summary = row.summary === undefined ? undefined : parseMoneyPolicySummary(row.summary);
  if (rule && summary && (moneyScopeKey(rule.scope) !== moneyScopeKey(summary.scope) || rule.currency !== summary.currency || Date.parse(rule.window_start) !== Date.parse(summary.window_start) || Date.parse(rule.window_end) !== Date.parse(summary.window_end))) throw new Error(`Malformed ${label}; measurement does not match its exact rule.`);
  return { policy_id: text(row.policy_id, `${label}.policy_id`), config_revision: typeof revision === 'string' ? revision : Number(revision), outcome: text(row.outcome, `${label}.outcome`), ...(rule ? { rule } : {}), ...(summary ? { summary } : {}) };
};
const park = (value: unknown, label: string): PolicyParkView => {
  const row = obj(value, label), revision = integer(row.revision, `${label}.revision`);
  return { park_id: text(row.park_id, `${label}.park_id`), principal_id: text(row.principal_id, `${label}.principal_id`),
    conversation_id: text(row.conversation_id, `${label}.conversation_id`), standing_agent_id: text(row.standing_agent_id, `${label}.standing_agent_id`),
    operation_id: text(row.operation_id, `${label}.operation_id`), attempt_id: text(row.attempt_id, `${label}.attempt_id`),
    state: text(row.state, `${label}.state`), reason: text(row.reason, `${label}.reason`), revision,
    created_at: text(row.created_at, `${label}.created_at`), updated_at: text(row.updated_at, `${label}.updated_at`),
    ...(row.request_policy === undefined ? {} : { request_policy: decision(row.request_policy, `${label}.request_policy`, parseRequestLimitRule) }),
    ...(row.time_policy === undefined ? {} : { time_policy: decision(row.time_policy, `${label}.time_policy`, timeRule) }),
    ...(row.money_policy === undefined ? {} : { money_policy: moneyDecision(row.money_policy, `${label}.money_policy`) }) };
};
const page = (value: unknown): PolicyParkPage => {
  const row = obj(value, 'policy_parks.page');
  if (!Array.isArray(row.items) || typeof row.has_more !== 'boolean') throw new Error('Malformed policy park page.');
  return { items: row.items.map((item, index) => park(item, `policy_parks.items[${index}]`)), total: integer(row.total, 'policy_parks.total'), has_more: row.has_more };
};
const action = (value: unknown): PolicyParkAction => {
  if (value === 'raise' || value === 'send_once' || value === 'cancel') return value;
  throw new Error('Malformed policy park ruling action.');
};
const receipt = (value: unknown): PolicyParkRulingReceipt => {
  const row = obj(value, 'policy_park.receipt');
  return { command_id: text(row.command_id, 'receipt.command_id'), park_id: text(row.park_id, 'receipt.park_id'),
    operation_id: text(row.operation_id, 'receipt.operation_id'), action: action(row.action), state: text(row.state, 'receipt.state'),
    ...(row.terminal_outcome === undefined ? {} : { terminal_outcome: text(row.terminal_outcome, 'receipt.terminal_outcome') }),
    ...(row.config_command_id === undefined ? {} : { config_command_id: text(row.config_command_id, 'receipt.config_command_id') }),
    ...(row.authorized_attempt_id === undefined ? {} : { authorized_attempt_id: text(row.authorized_attempt_id, 'receipt.authorized_attempt_id') }),
    ...(row.replacement_park_id === undefined ? {} : { replacement_park_id: text(row.replacement_park_id, 'receipt.replacement_park_id') }),
    ...(row.cause === undefined ? {} : { cause: text(row.cause, 'receipt.cause') }),
    created_at: text(row.created_at, 'receipt.created_at'), updated_at: text(row.updated_at, 'receipt.updated_at') };
};
export interface PolicyParkClient {
  readonly readPolicyParks: (after?: string) => Promise<PolicyParkPage>;
  readonly rulePolicyPark: (command: PolicyParkRuleCommand) => Promise<PolicyParkRulingReceipt>;
}
export function policyParkRequests(request: Request): PolicyParkClient {
  return {
    async readPolicyParks(after) {
      const command_id = crypto.randomUUID(), trace_id = crypto.randomUUID();
      const reply = obj(await request('query', Schema.PolicyParksRead, { schema_version: Schema.PolicyParksRead, command_id, trace_id, ...(after ? { after } : {}), limit: 32 }, [Schema.PolicyParksRead], 30_000), 'policy_parks.reply');
      if (reply.schema_version !== Schema.PolicyParksRead || reply.command_id !== command_id || reply.trace_id !== trace_id) throw new Error('The policy park reply did not match its read request.');
      return page(reply.page);
    },
    async rulePolicyPark(command) {
      const reply = obj(await request('command', Schema.PolicyParkRule, command as unknown as Record<string, unknown>, [Schema.PolicyParkRule], 30_000), 'policy_park.reply');
      if (reply.schema_version !== Schema.PolicyParkRule || reply.command_id !== command.command_id || reply.trace_id !== command.trace_id) throw new Error('The policy park ruling reply did not match its command.');
      const result = receipt(reply.receipt);
      if (result.command_id !== command.command_id || result.park_id !== command.park_id || result.action !== command.action) throw new Error('The policy park ruling receipt did not match its exact command.');
      return result;
    },
  };
}
