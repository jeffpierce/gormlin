import type { MoneyLimitRule, MoneyPolicySummary, RequestLimitRule, TimeLimitRule } from './requestPolicyWire';

export const POLICY_PARKS_READ = 'gormlin.policy_parks.read.v1';
export const POLICY_PARK_RULE = 'gormlin.policy_park.rule.v1';

export type PolicyTimeLimitRule = TimeLimitRule;
export interface PolicyMoneyDecision { readonly policy_id: string; readonly config_revision: number | string; readonly outcome: string; readonly rule?: MoneyLimitRule; readonly summary?: MoneyPolicySummary }
export interface PolicyParkDecision<T> {
  readonly policy_id: string;
  readonly config_revision: number | string;
  readonly outcome: string;
  readonly occupied_before?: number;
  readonly elapsed_milliseconds?: number;
  readonly rule?: T;
}
export interface PolicyParkView {
  readonly park_id: string;
  readonly principal_id: string;
  readonly conversation_id: string;
  readonly standing_agent_id: string;
  readonly operation_id: string;
  readonly attempt_id: string;
  readonly state: string;
  readonly reason: string;
  readonly revision: number;
  readonly created_at: string;
  readonly updated_at: string;
  readonly request_policy?: PolicyParkDecision<RequestLimitRule>;
  readonly time_policy?: PolicyParkDecision<PolicyTimeLimitRule>;
  readonly money_policy?: PolicyMoneyDecision;
}
export interface PolicyParkPage {
  readonly items: readonly PolicyParkView[];
  readonly total: number;
  readonly has_more: boolean;
}
export type PolicyParkAction = 'raise' | 'send_once' | 'cancel';
export interface PolicyParkRaise {
  readonly request_limit?: RequestLimitRule;
  readonly time_limit?: PolicyTimeLimitRule;
  readonly money_limit?: MoneyLimitRule;
}
export interface PolicyParkRuleCommand {
  readonly schema_version: typeof POLICY_PARK_RULE;
  readonly command_id: string;
  readonly trace_id: string;
  readonly park_id: string;
  readonly action: PolicyParkAction;
  readonly raise?: PolicyParkRaise;
  readonly observed_config_revision?: number;
}
export interface PolicyParkRulingReceipt {
  readonly command_id: string;
  readonly park_id: string;
  readonly operation_id: string;
  readonly action: PolicyParkAction;
  readonly state: string;
  readonly terminal_outcome?: string;
  readonly config_command_id?: string;
  readonly authorized_attempt_id?: string;
  readonly replacement_park_id?: string;
  readonly cause?: string;
  readonly created_at: string;
  readonly updated_at: string;
}
