export type UsageHistoryDays = 30 | 90;
export interface UsageHistoryDay {
  readonly date: string;
  readonly requests: number;
  readonly input_tokens: number;
  readonly output_tokens: number;
  /** Summed estimated cost per currency, as decimal strings. */
  readonly cost: Readonly<Record<string, string>>;
}
export interface UsageSessionBudget { readonly conversation_id: string; readonly tokens: number; readonly percent: number }
export interface UsageHistoryReply {
  readonly as_of: string;
  readonly days: UsageHistoryDays;
  readonly from: string;
  readonly to: string;
  readonly timezone: string;
  readonly points: readonly UsageHistoryDay[];
  readonly currencies: readonly string[];
  readonly requests: number;
  readonly unpriced_requests: number;
  /** Tokens per conversation (input + output); 0 means the budget is off. */
  readonly budget_tokens: number;
  readonly sessions: readonly UsageSessionBudget[];
  readonly sessions_total: number;
}
export interface UsageHistoryClient { usageHistory(days: UsageHistoryDays): Promise<UsageHistoryReply> }
